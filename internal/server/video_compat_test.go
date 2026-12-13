package server

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestMP4PlaybackModes(t *testing.T) {
	root := t.TempDir()
	book := Book{Format: "mp4", Path: "clip.mp4", root: root}
	if err := os.WriteFile(filepath.Join(root, book.Path), []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	request := func(method, query string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/book/1/file?preview=1"+query, nil)
		r.SetPathValue("action", "file")
		r.Header.Set("Range", "bytes=2-4")
		w := httptest.NewRecorder()
		serveBook(w, r, book)
		if w.Code != status {
			t.Fatalf("%s: got %d, want %d: %s", query, w.Code, status, w.Body)
		}
		return w
	}
	if w := request("GET", "", 206); w.Body.String() != "234" || w.Header().Get("Content-Range") != "bytes 2-4/10" {
		t.Fatal(w.Body, w.Header())
	}
	request("GET", "&compat=1&start=-1", 400)
	request("GET", "&compat=1&start=0", 503)
	if err := os.WriteFile(filepath.Join(root, "ffmpeg"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	request("HEAD", "&compat=1&start=0", 200)
	request("GET", "&compat=1&start=0", 422)
	videoTranscodes <- struct{}{}
	defer func() { <-videoTranscodes }()
	request("GET", "&compat=1&start=0", 429)
	request("GET", "", 206)
}
