package server

import (
	"bytes"
	"image"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestExtendedImageFormats(t *testing.T) {
	for _, ext := range []string{"tif", "tiff", "heic", "heif", "avif", "svg"} {
		if !imageFormats[ext] || !slices.Contains(libraryFormats["images"], ext) || !slices.Contains(normalizeLibraryFormats([]string{ext}), ext) {
			t.Errorf("missing image format %s", ext)
		}
	}
}

func TestConvertedImage(t *testing.T) {
	if _, err := exec.LookPath("vips"); err != nil {
		t.Skip("requires vips")
	}
	dir := t.TempDir()
	svg := filepath.Join(dir, "test.svg")
	if err := os.WriteFile(svg, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="600" height="300"><rect width="600" height="300" fill="red"/></svg>`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{"svg", "tiff", "tif", "heic", "heif", "avif"} {
		t.Run(ext, func(t *testing.T) {
			b := Book{root: dir, Path: "test." + ext, Format: ext}
			path := filepath.Join(dir, b.Path)
			if ext != "svg" {
				if out, err := exec.Command("vips", "copy", svg, path).CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, out)
				}
			}
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for action, width := range map[string]int{"file": 600, "cover": 420, "download": 0} {
				r := httptest.NewRequest("GET", "/"+action, nil)
				r.SetPathValue("action", action)
				w := httptest.NewRecorder()
				serveBook(w, r, b)
				if w.Code != 200 {
					t.Fatalf("%s: %d %s", action, w.Code, w.Body.String())
				}
				if action == "download" {
					if !bytes.Equal(original, w.Body.Bytes()) {
						t.Fatal("original changed")
					}
					continue
				}
				img, kind, err := image.Decode(w.Body)
				if err != nil || kind != "webp" || img.Bounds().Dx() != width || img.Bounds().Dy() != width/2 {
					t.Fatalf("%s: invalid preview %s %v", action, kind, err)
				}
			}
		})
	}
}
