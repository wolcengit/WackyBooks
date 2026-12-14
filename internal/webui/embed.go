package webui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed dist
var assets embed.FS

// Handler serves the embedded Vue application and reader assets.
func Handler() http.Handler {
	files, _ := fs.Sub(assets, "dist")
	static := http.FileServer(http.FS(files))
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		static.ServeHTTP(w, r)
	})
	// Only register embedded assets. Each compressed representation is built
	// once, on demand, even when several readers start at the same time.
	fs.WalkDir(files, "vendor/pdfjs", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			switch path.Ext(name) {
			case ".mjs", ".css", ".html", ".json", ".ftl", ".svg":
				mux.Handle("GET /"+name, pdfAsset(files, name, static))
			}
		}
		return err
	})
	return mux
}

func pdfAsset(files fs.FS, name string, static http.Handler) http.Handler {
	type representation struct {
		body []byte
		etag string
	}
	compressed := sync.OnceValue(func() *representation {
		raw, err := fs.ReadFile(files, name)
		if err != nil {
			return nil
		}
		var buf bytes.Buffer
		writer := gzip.NewWriter(&buf)
		if _, err := writer.Write(raw); err != nil || writer.Close() != nil {
			return nil
		}
		return &representation{buf.Bytes(), fmt.Sprintf("\"%x\"", sha256.Sum256(buf.Bytes()))}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Accept-Encoding")
		// Revalidate unversioned URLs so the viewer and worker upgrade together.
		w.Header().Set("Cache-Control", "public, no-cache")
		if r.Header.Get("Range") == "" && acceptsGzip(r.Header.Get("Accept-Encoding")) {
			if data := compressed(); data != nil {
				w.Header().Set("ETag", data.etag)
				w.Header().Set("Content-Encoding", "gzip")
				w.Header().Set("Content-Length", strconv.Itoa(len(data.body)))
				contentType := mime.TypeByExtension(path.Ext(name))
				if contentType == "" { // Fluent translation files
					contentType = "text/plain; charset=utf-8"
				}
				w.Header().Set("Content-Type", contentType)
				http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data.body))
				return
			}
		}
		static.ServeHTTP(w, r)
	})
}

func acceptsGzip(value string) bool {
	for item := range strings.SplitSeq(value, ",") {
		coding, params, _ := strings.Cut(item, ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		if key, q, ok := strings.Cut(params, "="); ok && strings.EqualFold(strings.TrimSpace(key), "q") {
			quality, err := strconv.ParseFloat(strings.TrimSpace(q), 64)
			return err == nil && quality > 0 && quality <= 1
		}
		return true
	}
	return false
}
