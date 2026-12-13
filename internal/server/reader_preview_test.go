package server

import (
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLargePreview(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "text")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	content := strings.Repeat("书", 100000)
	if _, err = f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	var result strings.Builder
	for page := 0; page < 3; page++ {
		r := httptest.NewRequest("GET", "/file?preview=1&page="+strconv.Itoa(page), nil)
		w := httptest.NewRecorder()
		if !previewFile(w, r, f, "md", int64(len(content))) || w.Code != 200 || !utf8.Valid(w.Body.Bytes()) || w.Body.Len() > textBlock+3 {
			t.Fatal(page, w.Code, w.Body.Len())
		}
		result.Write(w.Body.Bytes())
	}
	if result.String() != content {
		t.Fatal("text changed across page boundaries")
	}
	for _, format := range []string{"pdf", "mp4", "webm", "epub", "cbz", "mobi", "azw", "azw3", "fb2"} {
		w := httptest.NewRecorder()
		handled := previewFile(w, httptest.NewRequest("GET", "/file?preview=1", nil), f, format, 1<<30)
		stream := format == "pdf" || format == "webm" || format == "mp4"
		if handled == stream || handled && w.Code != 413 {
			t.Fatal(format, w.Code)
		}
	}
}

func TestFileFormat(t *testing.T) {
	formats := map[string]bool{
		"book.PDF":      true,
		"book.CHM":      true,
		"movie.MP4":     true,
		"movie.mp4":     true,
		"movie.mov":     false,
		"movie.mp4.tmp": false,
	}
	for name, want := range formats {
		got := false
		for _, format := range supportedFormats {
			if fileFormat(name) == format {
				got = true
				break
			}
		}
		if got != want {
			t.Errorf("fileFormat(%q) supported = %v, want %v", name, got, want)
		}
	}
}
