package server

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func awaitArtifact(t *testing.T, request func() *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; {
		w := request()
		if w.Code != http.StatusAccepted {
			return w
		}
		if w.Header().Get("X-Wacky-Preparing") != "1" || time.Now().After(deadline) {
			t.Fatalf("artifact did not finish: %d %s", w.Code, w.Body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestOfflineArtifactLifecycle(t *testing.T) {
	cache := artifactCache{items: make(map[string]*offlineArtifact)}
	var launches atomic.Int32
	release := make(chan struct{})
	generate := func(w http.ResponseWriter, r *http.Request) {
		launches.Add(1)
		<-release
		if r.Context().Err() == nil && r.Header.Get("Range") == "" {
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, "0123456789")
		}
	}
	request := func(rangeValue, ifRange string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/file?offline=1", nil)
		r.Header.Set("Range", rangeValue)
		r.Header.Set("If-Range", ifRange)
		w := httptest.NewRecorder()
		cache.serve(w, r, "sample", generate)
		return w
	}
	for i := 0; i < 4; i++ {
		if w := request("bytes=3-", ""); w.Code != 202 {
			t.Fatal(w.Code)
		}
	}
	close(release)
	full := awaitArtifact(t, func() *httptest.ResponseRecorder { return request("", "") })
	tag := full.Header().Get("ETag")
	if full.Code != 200 || tag == "" || full.Body.String() != "0123456789" || launches.Load() != 1 {
		t.Fatal(full.Code, full.Header(), full.Body.String(), launches.Load())
	}
	part := request("bytes=3-", tag)
	if part.Code != 206 || part.Body.String() != "3456789" || part.Header().Get("Content-Range") != "bytes 3-9/10" {
		t.Fatal(part.Code, part.Header(), part.Body.String())
	}
	replaced := request("bytes=3-", `"wrong"`)
	if replaced.Code != 200 || replaced.Body.String() != full.Body.String() {
		t.Fatal(replaced.Code, replaced.Body.String())
	}
	cache.mu.Lock()
	item := cache.items["sample"]
	item.expires = time.Now().Add(-time.Second)
	cache.mu.Unlock()
	cache.expire("sample", item)
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.used != 0 || len(cache.items) != 0 {
		t.Fatal("expired artifact still cached")
	}
}

func TestOfflineVideoRealConversion(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("FFmpeg not installed")
	}
	if err := exec.Command(ffmpeg, "-version").Run(); err != nil {
		t.Skipf("FFmpeg cannot run: %v", err)
	}
	t.Setenv("WACKY_VIDEO_ENCODER", "cpu")
	root := t.TempDir()
	book := Book{Format: "webm", Path: "clip.webm", root: root}
	source := filepath.Join(root, book.Path)
	convertSource := func(color string) {
		t.Helper()
		if out, err := exec.Command(ffmpeg, "-y", "-f", "lavfi", "-i", "color=c="+color+":s=96x64:r=12:d=1", "-threads", "1", "-c:v", "libvpx", source).CombinedOutput(); err != nil {
			t.Fatalf("create video: %v %s", err, out)
		}
	}
	convertSource("blue")
	request := func(params, rangeValue, tag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/book/1/file?compat=1&start=0&software=1"+params, nil)
		r.SetPathValue("action", "file")
		r.Header.Set("Range", rangeValue)
		r.Header.Set("If-Range", tag)
		w := httptest.NewRecorder()
		serveBook(w, r, book)
		return w
	}
	online := request("", "", "")
	if online.Code != 200 || online.Header().Get("Accept-Ranges") != "none" || !bytes.Contains(online.Body.Bytes(), []byte("moov")) {
		t.Fatal(online.Code, online.Header(), online.Body.Len())
	}
	if w := request("&offline=1", "", ""); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	full := awaitArtifact(t, func() *httptest.ResponseRecorder { return request("&offline=1", "", "") })
	tag := full.Header().Get("ETag")
	if full.Code != 200 || tag == "" || !bytes.Contains(full.Body.Bytes(), []byte("moov")) {
		t.Fatal(full.Code, full.Header(), full.Body.String())
	}
	part := request("&offline=1", "bytes=140-", tag)
	if part.Code != 206 || !bytes.Equal(full.Body.Bytes()[140:], part.Body.Bytes()) || !strings.HasPrefix(part.Header().Get("Content-Range"), "bytes 140-") {
		t.Fatal(part.Code, part.Header(), part.Body.Len())
	}
	convertSource("red")
	newFile := awaitArtifact(t, func() *httptest.ResponseRecorder { return request("&offline=1", "bytes=140-", tag) })
	if newFile.Code != 200 || newFile.Header().Get("ETag") == tag || bytes.Equal(full.Body.Bytes(), newFile.Body.Bytes()) {
		t.Fatal(newFile.Code, newFile.Header(), newFile.Body.Len())
	}
	bad := awaitArtifact(t, func() *httptest.ResponseRecorder { return request("&offline=1&audio=999", "", "") })
	if bad.Code != 422 || bad.Header().Get("ETag") != "" {
		t.Fatal(bad.Code, bad.Header())
	}
}

func TestOfflinePreviewAndSubtitleRanges(t *testing.T) {
	request := func(path, tag string, serve func(http.ResponseWriter, *http.Request)) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Range", "bytes=4-")
		r.Header.Set("If-Range", tag)
		serve(w, r)
		return w
	}
	subtitle := func(w http.ResponseWriter, r *http.Request) {
		writeVTT(w, r, []byte("WEBVTT\n\n00:00.000 --> 00:01.000\nhello\n"))
	}
	full := request("/?offline=1", `"stale"`, subtitle)
	part := request("/?offline=1", full.Header().Get("ETag"), subtitle)
	shifted := request("/?offline=1&shiftMs=500", full.Header().Get("ETag"), subtitle)
	online := request("/", "", subtitle)
	if part.Code != 206 || part.Body.String() != full.Body.String()[4:] || shifted.Code != 200 ||
		shifted.Header().Get("ETag") == full.Header().Get("ETag") || online.Code != 200 || online.Body.String() != full.Body.String() {
		t.Fatal(full.Code, part.Code, shifted.Code, online.Code)
	}
	name := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(name, []byte("Hello world"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := request("/?offline=1", "", func(w http.ResponseWriter, r *http.Request) {
		if err := serveTXT(w, r, f, 11); err != nil {
			t.Fatal(err)
		}
	})
	if w.Code != 206 || w.Body.String() != "o world" || w.Header().Get("X-Text-Encoding") == "" {
		t.Fatal(w.Code, w.Body.String(), w.Header())
	}
}
