package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

func offlineRequest(r *http.Request) bool { return r.URL.Query().Get("offline") == "1" }

func offlineBytes(w http.ResponseWriter, r *http.Request, data []byte) {
	if !offlineRequest(r) {
		_, _ = w.Write(data)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf("\"%x\"", sha256.Sum256(data)))
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

// Include nanosecond timestamps and inode identity so that replacing a file
// with a different file of the same length cannot validate an old partial.
func fileIdentity(info os.FileInfo) string {
	value := fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
	value += systemFileIdentity(info)
	return value
}

func offlineFile(w http.ResponseWriter, r *http.Request, name string, f *os.File, info os.FileInfo) {
	if offlineRequest(r) {
		w.Header().Set("ETag", fmt.Sprintf("\"%x\"", sha256.Sum256([]byte(fileIdentity(info)))))
		w.Header().Set("Cache-Control", "private, no-store")
	}
	http.ServeContent(w, r, name, info.ModTime(), f)
}

const (
	offlineArtifactLimit = 2 << 30
	offlineCacheLimit    = 4 << 30
	offlineCacheEntries  = 24
	offlineArtifactTTL   = 30 * time.Minute
)

var offlineMedia = artifactCache{items: make(map[string]*offlineArtifact)}

type artifactCache struct {
	mu    sync.Mutex
	items map[string]*offlineArtifact
	used  int64 // Reserve the maximum output for each running conversion.
}

type offlineArtifact struct {
	file         *os.File
	size         int64
	etag, mime   string
	expires      time.Time
	status, refs int
}

func (c *artifactCache) drop(key string, item *offlineArtifact) {
	delete(c.items, key)
	if item.file != nil {
		item.file.Close()
		c.used -= item.size
	}
}

func (c *artifactCache) expire(key string, item *offlineArtifact) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items[key] == item && item.refs == 0 && !time.Now().Before(item.expires) {
		c.drop(key, item)
	}
}

func preparingArtifact(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "2")
	w.Header().Set("X-Wacky-Preparing", "1")
	fail(w, http.StatusAccepted, "正在生成离线文件")
}

// Call only after the normal session and resource checks. The job outlives the
// initiating request, while every poll and Range request is authorized again.
func (c *artifactCache) serve(w http.ResponseWriter, r *http.Request, key string, generate func(http.ResponseWriter, *http.Request)) {
	w.Header().Set("Cache-Control", "private, no-store")
	c.mu.Lock()
	item := c.items[key]
	if item != nil && item.status != 0 && item.refs == 0 && !time.Now().Before(item.expires) {
		c.drop(key, item)
		item = nil
	}
	if item != nil {
		status := item.status
		if status == http.StatusOK {
			item.refs++
		}
		c.mu.Unlock()
		switch status {
		case 0:
			preparingArtifact(w)
		case http.StatusOK:
			defer func() {
				c.mu.Lock()
				item.refs--
				c.mu.Unlock()
				c.expire(key, item)
			}()
			w.Header().Set("ETag", item.etag)
			w.Header().Set("Content-Type", item.mime)
			http.ServeContent(w, r, "", time.Time{}, io.NewSectionReader(item.file, 0, item.size))
		default:
			fail(w, status, "无法生成离线文件，请检查转码支持和服务器临时空间")
		}
		return
	}
	for c.used+offlineArtifactLimit > offlineCacheLimit || len(c.items) >= offlineCacheEntries {
		var oldest *offlineArtifact
		var oldestKey string
		for k, candidate := range c.items {
			if candidate.status != 0 && candidate.refs == 0 && (oldest == nil || candidate.expires.Before(oldest.expires)) {
				oldest, oldestKey = candidate, k
			}
		}
		if oldest == nil {
			c.mu.Unlock()
			fail(w, http.StatusTooManyRequests, "离线转换繁忙，请稍后重试")
			return
		}
		c.drop(oldestKey, oldest)
	}
	item = &offlineArtifact{}
	c.items[key] = item
	c.used += offlineArtifactLimit
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	job := r.Clone(ctx)
	job.Method = http.MethodGet
	job.Header = make(http.Header)
	go func() {
		defer cancel()
		out := &artifactWriter{header: make(http.Header), hash: sha256.New()}
		f, err := os.CreateTemp("", "wacky-offline-*")
		if err != nil {
			out.status = http.StatusServiceUnavailable
		} else if err = os.Remove(f.Name()); err != nil {
			f.Close()
			out.status = http.StatusServiceUnavailable
		} else {
			out.file = f
			generate(out, job)
		}
		if out.status == 0 || out.status == http.StatusOK {
			switch {
			case out.err != nil:
				out.status = http.StatusInsufficientStorage
			case out.n == 0 || ctx.Err() != nil:
				out.status = http.StatusUnprocessableEntity
			default:
				out.status = http.StatusOK
			}
		}
		c.mu.Lock()
		c.used -= offlineArtifactLimit
		item.status = out.status
		ttl := 30 * time.Second
		if out.status == http.StatusOK {
			item.file, item.size = f, out.n
			item.mime = out.header.Get("Content-Type")
			item.etag = fmt.Sprintf("\"%x\"", out.hash.Sum(nil))
			c.used += item.size
			ttl = offlineArtifactTTL
		} else if out.file != nil {
			f.Close()
		}
		item.expires = time.Now().Add(ttl)
		c.mu.Unlock()
		time.AfterFunc(ttl, func() { c.expire(key, item) })
	}()
	preparingArtifact(w)
}

type artifactWriter struct {
	header http.Header
	file   *os.File
	hash   hash.Hash
	n      int64
	status int
	err    error
}

func (w *artifactWriter) Header() http.Header    { return w.header }
func (w *artifactWriter) WriteHeader(status int) { w.status = status }
func (w *artifactWriter) Write(p []byte) (int, error) {
	if w.status >= 300 {
		return len(p), nil
	}
	if w.err == nil && int64(len(p)) > offlineArtifactLimit-w.n {
		w.err = errors.New("offline artifact exceeds size limit")
	}
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.file.Write(p)
	w.hash.Write(p[:n])
	w.n += int64(n)
	w.err = err
	return n, err
}

func artifactSource(b Book, info os.FileInfo, parameters ...string) string {
	values := append([]string{b.root, b.Path, b.Format, fileIdentity(info)}, parameters...)
	for i, value := range values {
		values[i] = strconv.Quote(value)
	}
	return fmt.Sprint(values)
}

func serveOfflineAudio(w http.ResponseWriter, r *http.Request, source Book, offset, seconds float64, cue bool) {
	if !cue {
		seconds = 0
	}
	identity := func() (string, error) {
		f, err := source.open()
		if err != nil {
			return "", err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return "", err
		}
		q := r.URL.Query()
		font := ""
		if isMIDI(source.Format) {
			font = soundFont()
			if st, err := os.Stat(font); err == nil {
				font += fileIdentity(st)
			}
		}
		return artifactSource(source, info, q.Get("compat"), q.Get("start"), fmt.Sprint(offset), fmt.Sprint(seconds), font), nil
	}
	serveGenerated(w, r, source, identity, func(w http.ResponseWriter, r *http.Request, f *os.File) {
		if isMIDI(source.Format) {
			serveMIDI(w, r, f)
		} else {
			serveCompatibleAudio(w, r, f, source.Format, offset, seconds)
		}
	})
}

func serveOfflineVideo(w http.ResponseWriter, r *http.Request, source Book) {
	identity := func() (string, error) {
		root, err := os.OpenRoot(source.root)
		if err != nil {
			return "", err
		}
		defer root.Close()
		info, err := root.Stat(source.Path)
		if err != nil {
			return "", err
		}
		q := r.URL.Query()
		params := []string{q.Get("compat"), q.Get("start"), q.Get("tone"), q.Get("audio"), q.Get("bitmap"), q.Get("delay"), q.Get("software")}
		var deps []string
		if source.Format == "m3u8" || source.Format == "bdmv" {
			var p videoPlaylist
			if source.Format == "m3u8" {
				p, err = localHLS(root, source.Path, 0)
				if err != nil {
					return "", err
				}
			} else {
				p = folderPlaylist(source)
			}
			deps = append(deps, p.children...)
			deps = append(deps, p.init)
			for _, part := range p.parts {
				deps = append(deps, part.name)
			}
		}
		if id := q.Get("bitmap"); id != "" {
			for _, t := range source.sidecarTracks() {
				if t.ID == id && t.Bitmap {
					deps = append(deps, t.sideFile, t.subFile)
					break
				}
			}
		}
		for _, name := range deps {
			if name == "" {
				continue
			}
			st, err := root.Stat(name)
			if err != nil {
				return "", err
			}
			params = append(params, name, fileIdentity(st))
		}
		return artifactSource(source, info, params...), nil
	}
	serveGenerated(w, r, source, identity, func(w http.ResponseWriter, r *http.Request, f *os.File) {
		serveCompatibleMP4(w, r, f, source)
	})
}

func serveGenerated(w http.ResponseWriter, r *http.Request, source Book, identity func() (string, error), generate func(http.ResponseWriter, *http.Request, *os.File)) {
	key, err := identity()
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "离线资源不可用")
		return
	}
	offlineMedia.serve(w, r, key, func(w http.ResponseWriter, job *http.Request) {
		f, err := source.open()
		if err != nil {
			fail(w, http.StatusNotFound, "离线资源不可用")
			return
		}
		defer f.Close()
		check := func() bool {
			current, err := identity()
			return err == nil && current == key
		}
		if !check() {
			fail(w, http.StatusConflict, "离线资源已变更，请重试")
			return
		}
		generate(w, job, f)
		if !check() {
			fail(w, http.StatusConflict, "离线资源已变更，请重试")
		}
	})
}
