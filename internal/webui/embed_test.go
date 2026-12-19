package webui

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestPDFAssetDelivery(t *testing.T) {
	handler := Handler()
	const url = "/vendor/pdfjs/build/pdf.worker.mjs"
	original, err := assets.ReadFile("dist" + url)
	if err != nil {
		t.Fatal(err)
	}
	serve := func(method, encoding, etag, byteRange string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, nil)
		r.Header.Set("Accept-Encoding", encoding)
		r.Header.Set("If-None-Match", etag)
		r.Header.Set("Range", byteRange)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	w := serve("GET", "br, gzip, deflate", "", "")
	h := w.Header()
	if w.Code != 200 || h.Get("Content-Encoding") != "gzip" || h.Get("Vary") != "Accept-Encoding" ||
		!strings.Contains(h.Get("Content-Type"), "javascript") || h.Get("Cache-Control") != "public, no-cache" {
		t.Fatalf("unexpected worker response: %d %v", w.Code, h)
	}
	etag := h.Get("ETag")
	if etag == "" || w.Body.Len() >= len(original) || h.Get("Content-Length") != strconv.Itoa(w.Body.Len()) {
		t.Fatalf("invalid worker metadata: %v", h)
	}
	reader, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if data, err := io.ReadAll(reader); err != nil || !bytes.Equal(data, original) {
		t.Fatalf("worker did not round trip: %v", err)
	}
	if head := serve("HEAD", "gzip", "", ""); head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != h.Get("Content-Length") || head.Header().Get("ETag") != etag {
		t.Fatalf("unexpected HEAD response: %d %v", head.Code, head.Header())
	}
	if cached := serve("GET", "gzip", etag, ""); cached.Code != 304 || cached.Body.Len() != 0 || cached.Header().Get("ETag") != etag {
		t.Fatalf("unexpected cache response: %d %v", cached.Code, cached.Header())
	}
	for _, encoding := range []string{"", "br", "gzip;q=0.0, br"} {
		plain := serve("GET", encoding, etag, "")
		if plain.Code != 200 || plain.Header().Get("Content-Encoding") != "" || plain.Header().Get("Vary") != "Accept-Encoding" || !bytes.Equal(plain.Body.Bytes(), original) {
			t.Fatalf("unexpected uncompressed response for %q: %d %v", encoding, plain.Code, plain.Header())
		}
	}
	part := serve("GET", "gzip", "", "bytes=0-99")
	if part.Code != 206 || part.Header().Get("Content-Encoding") != "" || !bytes.Equal(part.Body.Bytes(), original[:100]) {
		t.Fatalf("unexpected partial response: %d %v", part.Code, part.Header())
	}
}

func TestPDFCacheScope(t *testing.T) {
	handler := Handler()
	for _, url := range []string{"/", "/prose-reader.js", "/vendor/pdfjs/VERSION"} {
		r := httptest.NewRequest("GET", url, nil)
		r.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Encoding") != "" {
			t.Errorf("unexpected response for %s: %d %v", url, w.Code, w.Header())
		}
	}
}

func TestBookLink(t *testing.T) {
	handler := Handler()
	for _, id := range []string{"42", "0", "bad"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "/open/book/"+id, nil))
		if id == "42" {
			if w.Code != 302 || w.Header().Get("Location") != "/#read/42" {
				t.Fatal(w.Code, w.Header())
			}
		} else if w.Code != 404 {
			t.Fatal(w.Code)
		}
	}
}
