package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	chmTextLimit  = 4 << 20
	chmImageLimit = 8 << 20
	chmListLimit  = 8 << 20
)

var (
	chmSlots    = make(chan struct{}, 2)
	errCHMLimit = errors.New("CHM entry too large")
	errCHMTool  = errors.New("missing 7-Zip")
)

type chmEntry struct {
	name string
	size int64
}

type chmIndex struct {
	info      os.FileInfo
	chapters  []chmEntry
	titles    []string
	outline   []*chmSection
	pages     map[string]int
	images    []chmEntry
	resources map[string]int
}

// Cache only immutable indexes. Each request must still open the authorized book.
var chmCache struct {
	sync.Mutex
	items []*chmIndex
}

func chmRun(ctx context.Context, f *os.File, entry *chmEntry, limit int64) ([]byte, error) {
	args := []string{"l", "-slt", "-ba", "-sccUTF-8", "-tChm", "--", "/proc/self/fd/3"}
	if entry != nil {
		if entry.size > limit {
			return nil, errCHMLimit
		}
		args = []string{"x", "-so", "-spd", "-ssc", "-tChm", "--", "/proc/self/fd/3", entry.name}
	}
	bin, err := exec.LookPath("7zz")
	if err != nil {
		if bin, err = exec.LookPath("7z"); err != nil {
			return nil, errCHMTool
		}
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.ExtraFiles = []*os.File{f}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(stdout, limit+1))
	stdout.Close()
	waitErr := cmd.Wait()
	if int64(len(data)) > limit {
		return nil, errCHMLimit
	}
	if err != nil {
		return nil, err
	}
	if waitErr != nil {
		return nil, waitErr
	}
	if entry != nil && int64(len(data)) != entry.size {
		return nil, errors.New("CHM entry size mismatch")
	}
	return data, nil
}

func listCHM(data []byte) (pages, images []chmEntry, toc *chmEntry) {
	var name string
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, "\r\n")
		if value, ok := strings.CutPrefix(line, "Path = "); ok {
			name = value
			continue
		}
		value, ok := strings.CutPrefix(line, "Size = ")
		if !ok || name == "" {
			continue
		}
		size, err := strconv.ParseInt(value, 10, 64)
		entry := chmEntry{name, size}
		name = ""
		if err != nil || size <= 0 || len(entry.name) > 2048 || strings.HasPrefix(entry.name, "@") || strings.ContainsAny(entry.name, "\r\n\x00") {
			continue
		}
		switch ext := fileFormat(entry.name); ext {
		case "hhc":
			if toc == nil && size <= chmTextLimit {
				toc = &entry
			}
		case "html", "htm", "xhtml", "shtml":
			pages = append(pages, entry)
		default:
			if imageFormats[ext] {
				images = append(images, entry)
			}
		}
	}
	return
}

func openCHM(ctx context.Context, f *os.File, info os.FileInfo) (*chmIndex, error) {
	chmCache.Lock()
	for _, idx := range chmCache.items {
		if os.SameFile(info, idx.info) && info.Size() == idx.info.Size() && info.ModTime().Equal(idx.info.ModTime()) {
			chmCache.Unlock()
			return idx, nil
		}
	}
	chmCache.Unlock()
	list, err := chmRun(ctx, f, nil, chmListLimit)
	if err != nil {
		return nil, err
	}
	pages, images, toc := listCHM(list)
	if len(pages) == 0 {
		return nil, errors.New("no HTML chapters")
	}
	if len(pages) > 20000 || len(images) > 50000 {
		return nil, errCHMLimit
	}
	var contents []byte
	if toc != nil {
		// A missing or malformed sitemap can still be read in archive order.
		contents, _ = chmRun(ctx, f, toc, chmTextLimit)
	}
	idx := buildCHMIndex(pages, images, toc, contents)
	idx.info = info
	chmCache.Lock()
	chmCache.items = append(chmCache.items, idx)
	if len(chmCache.items) > 4 {
		chmCache.items = slices.Delete(chmCache.items, 0, 1)
	}
	chmCache.Unlock()
	return idx, nil
}

func serveCHM(w http.ResponseWriter, r *http.Request, b Book, f *os.File, info os.FileInfo) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	select {
	case chmSlots <- struct{}{}:
		defer func() { <-chmSlots }()
	case <-ctx.Done():
		fail(w, 503, "CHM 阅读器繁忙，请稍后重试。")
		return
	}
	report := func(err error) {
		logFailure(w, "chm_read", err)
		switch {
		case errors.Is(err, errCHMLimit):
			fail(w, 413, "CHM 目录、章节或插图过大，请下载原文件阅读。")
		case errors.Is(err, errCHMTool):
			fail(w, 503, "服务器未安装 7-Zip，无法在线阅读 CHM。")
		case ctx.Err() != nil:
			fail(w, 504, "CHM 读取超时，请重试或下载原文件。")
		default:
			fail(w, 422, "CHM 文件损坏或没有可读取的章节。")
		}
	}
	idx, err := openCHM(ctx, f, info)
	if err != nil {
		report(err)
		return
	}
	action := r.PathValue("action")
	if action == "manifest" {
		if r.URL.Query().Get("outline") == "1" {
			reply(w, struct {
				Titles  []string      `json:"titles"`
				Outline []*chmSection `json:"outline,omitempty"`
			}{idx.titles, idx.outline})
		} else {
			reply(w, idx.titles)
		}
		return
	}
	entries, limit := idx.chapters, chmTextLimit
	if action == "resource" {
		entries, limit = idx.images, chmImageLimit
	}
	n, err := strconv.Atoi(r.URL.Query().Get("index"))
	if err != nil || n < 0 || n >= len(entries) {
		fail(w, 404, "找不到 CHM 章节或插图。")
		return
	}
	data, err := chmRun(ctx, f, &entries[n], int64(limit))
	if err != nil {
		report(err)
		return
	}
	if action == "resource" {
		kind := detectImage(data)
		if kind == "" || !fitsImage(bytes.NewReader(data), kind, 12000000) {
			fail(w, 422, "CHM 插图过大或格式无效。")
			return
		}
		w.Header().Set("Content-Type", kind)
		offlineBytes(w, r, data)
		return
	}
	body, err := idx.render(entries[n].name, data, fmt.Sprintf("/api/book/%d/resource?index=", b.ID))
	if err != nil {
		report(err)
		return
	}
	reply(w, body)
}
