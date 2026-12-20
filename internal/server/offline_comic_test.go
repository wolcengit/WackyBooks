package server

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func comicTestImage(t *testing.T, red uint8) []byte {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, 2, 2))
	m.Set(0, 0, color.RGBA{R: red, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, m); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func comicTestTar(t *testing.T, path string, files [][]byte, compressed bool) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out io.Writer = f
	var gz *gzip.Writer
	if compressed {
		gz = gzip.NewWriter(f)
		out = gz
	}
	archive := tar.NewWriter(out)
	for i, key := range []string{"Chapter 1/Page 10.png", "Chapter 1/Page 2.png"} {
		data := files[i]
		if err := archive.WriteHeader(&tar.Header{Name: key, Mode: 0600, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// Represent two ordinary, stored RAR4 members so the test needs only an
// extractor. CRC values are part of the archive encoding.
func comicTestRar(t *testing.T, file string, images [][]byte) {
	t.Helper()
	var out bytes.Buffer
	out.WriteString("Rar!\x1a\x07\x00")
	block := func(kind byte, flags uint16, body, data []byte) {
		b := make([]byte, 7+len(body))
		b[2] = kind
		binary.LittleEndian.PutUint16(b[3:], flags)
		binary.LittleEndian.PutUint16(b[5:], uint16(len(b)))
		copy(b[7:], body)
		binary.LittleEndian.PutUint16(b, uint16(crc32.ChecksumIEEE(b[2:])))
		out.Write(b)
		out.Write(data)
	}
	block(0x73, 0, make([]byte, 6), nil)
	for i, key := range []string{"Page 10.png", "Page 2.png"} {
		data := images[i]
		h := make([]byte, 25+len(key))
		binary.LittleEndian.PutUint32(h, uint32(len(data)))
		binary.LittleEndian.PutUint32(h[4:], uint32(len(data)))
		h[8] = 3
		binary.LittleEndian.PutUint32(h[9:], crc32.ChecksumIEEE(data))
		h[17] = 20
		h[18] = 0x30
		binary.LittleEndian.PutUint16(h[19:], uint16(len(key)))
		binary.LittleEndian.PutUint32(h[21:], 0100644)
		copy(h[25:], key)
		block(0x74, 0x8000, h, data)
	}
	block(0x7b, 0, nil, nil)
	if err := os.WriteFile(file, out.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestOfflineComicFormats(t *testing.T) {
	samples := [][]byte{comicTestImage(t, 10), comicTestImage(t, 2)}
	for _, tc := range []struct{ name, format string }{
		{"tar", "cbt"}, {"gzip", "cbt"}, {"bzip2", "cbt"}, {"xz", "cbt"}, {"7z", "cb7"}, {"rar", "cbr"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "sample."+tc.format)
			switch tc.name {
			case "tar", "gzip":
				comicTestTar(t, file, samples, tc.name == "gzip")
			case "bzip2", "xz":
				bin, err := exec.LookPath(tc.name)
				if err != nil {
					t.Skip("compressor unavailable")
				}
				tarFile := filepath.Join(dir, "fixture.tar")
				comicTestTar(t, tarFile, samples, false)
				encoded, err := exec.Command(bin, "-c", tarFile).Output()
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(file, encoded, 0600); err != nil {
					t.Fatal(err)
				}
			case "7z":
				bin, err := comicLookup()
				if err != nil {
					t.Skip("7-Zip unavailable")
				}
				for i, key := range []string{"Page 10.png", "Page 2.png"} {
					if err := os.WriteFile(filepath.Join(dir, key), samples[i], 0600); err != nil {
						t.Fatal(err)
					}
				}
				cmd := exec.Command(bin, "a", "-t7z", "-mmt=1", file, "Page 10.png", "Page 2.png")
				cmd.Dir = dir
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s: %v", out, err)
				}
			case "rar":
				comicTestRar(t, file, samples)
			}
			if tc.name == "xz" || tc.name == "rar" {
				if _, err := comicLookup(); err != nil {
					t.Skip("7-Zip unavailable")
				}
			}
			f, err := os.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			pages, err := readComicPages(ctx, f, tc.format)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err = writeComicZip(&buf, pages); err != nil {
				t.Fatal(err)
			}
			z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
			if err != nil || len(z.File) != 2 {
				t.Fatalf("output is not a two-page CBZ: %v", err)
			}
			for i, file := range z.File {
				r, err := file.Open()
				if err != nil {
					t.Fatal(err)
				}
				data, err := io.ReadAll(r)
				r.Close()
				if err != nil || !bytes.Equal(data, samples[1-i]) {
					t.Fatalf("page %d not in natural order", i+1)
				}
			}
		})
	}
}

func TestOfflineComicPreparedRange(t *testing.T) {
	dir := t.TempDir()
	comicTestTar(t, filepath.Join(dir, "sample.cbt"), [][]byte{comicTestImage(t, 10), comicTestImage(t, 2)}, true)
	book := Book{Path: "sample.cbt", Format: "cbt", root: dir}
	req := httptest.NewRequest("GET", "/api/book/1/file?offline=1&comic=cbz", nil)
	first := httptest.NewRecorder()
	serveOfflineComic(first, req, book)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first request: %d %s", first.Code, first.Body)
	}
	var whole *httptest.ResponseRecorder
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		whole = httptest.NewRecorder()
		serveOfflineComic(whole, req, book)
		if whole.Code != 202 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if whole == nil || whole.Code != 200 || whole.Header().Get("Content-Type") != comicMIME {
		t.Fatal(whole)
	}
	req.Header.Set("Range", "bytes=1-10")
	req.Header.Set("If-Range", whole.Header().Get("ETag"))
	part := httptest.NewRecorder()
	serveOfflineComic(part, req, book)
	if part.Code != 206 || !bytes.Equal(part.Body.Bytes(), whole.Body.Bytes()[1:11]) {
		t.Fatal(part)
	}
}

func TestOfflineComicRejectsInvalidSizes(t *testing.T) {
	for _, size := range []string{"0", "25165825", "bad"} {
		_, err := comicArchiveList(bytes.NewBufferString("Path = image.png\nSize = " + size + "\nCRC = 11234567\nEncrypted = -\n\n"))
		if err == nil {
			t.Fatal(size)
		}
	}
}
