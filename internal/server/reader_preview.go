package server

import (
	"encoding/binary"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const textBlock = 128 << 10

// Move both adjacent boundaries forward to the same UTF-8 character.
func textBoundary(f *os.File, offset, size int64) int64 {
	if offset == 0 || offset >= size {
		return offset
	}
	var buf [4]byte
	n, _ := f.ReadAt(buf[:], offset)
	for i, b := range buf[:n] {
		if utf8.RuneStart(b) {
			return offset + int64(i)
		}
	}
	return offset
}

func previewFile(w http.ResponseWriter, r *http.Request, f *os.File, format string, size int64) bool {
	switch format {
	case "txt":
		if err := serveTXT(w, r, f, size); err != nil {
			logFailure(w, "text_decode", err)
			fail(w, 422, "文本读取失败，请检查文件或切换编码。")
		}
		return true
	case "pdf", "mp4", "webm", "chm":
		return false
	case "epub", "cbz":
		if size <= 128<<20 {
			z, err := archive(f)
			if err != nil {
				logFailure(w, "archive_open", err)
				fail(w, 422, "压缩包损坏，无法预览。")
				return true
			}
			remaining := uint64(512 << 20)
			if len(z.File) <= 20000 {
				for _, entry := range z.File {
					if entry.UncompressedSize64 > 64<<20 || entry.UncompressedSize64 > remaining {
						logFailure(w, "archive_expansion_limit", nil)
						fail(w, 413, "书籍解压后过大，请下载原文件阅读。")
						return true
					}
					remaining -= entry.UncompressedSize64
				}
				return false
			}
		}
	case "mobi", "azw", "azw3", "fb2":
		if size <= 64<<20 && (format != "fb2" || size <= 16<<20) {
			return false
		}
	default:
		if imageFormats[format] || size <= textBlock {
			return false
		}
		count := (size-1)/textBlock + 1
		page, _ := strconv.ParseInt(r.URL.Query().Get("page"), 10, 64)
		page = max(0, min(page, count-1))
		start := textBoundary(f, page*textBlock, size)
		end := textBoundary(f, min(size, (page+1)*textBlock), size)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Text-Pages", strconv.FormatInt(count, 10))
		w.Header().Set("X-Text-Page", strconv.FormatInt(page, 10))
		http.ServeContent(w, r, "preview.txt", time.Time{}, io.NewSectionReader(f, start, end-start))
		return true
	}
	logFailure(w, "preview_limit", nil)
	fail(w, 413, "书籍过大，无法在线预览，请下载原文件阅读。")
	return true
}

func fitsImage(reader io.Reader, kind string, limit int64) bool {
	var width, height int64
	if kind == "image/webp" || kind == "image/bmp" {
		var h [30]byte
		if _, err := io.ReadFull(reader, h[:]); err != nil {
			return false
		}
		le := binary.LittleEndian
		if kind == "image/bmp" {
			if le.Uint32(h[14:]) == 12 {
				width, height = int64(le.Uint16(h[18:])), int64(le.Uint16(h[20:]))
			} else {
				width, height = int64(int32(le.Uint32(h[18:]))), int64(int32(le.Uint32(h[22:])))
				if height < 0 {
					height = -height
				}
			}
		} else {
			switch string(h[12:16]) {
			case "VP8X":
				width, height = int64(le.Uint32(h[24:])&0xffffff)+1, int64(le.Uint32(h[26:])>>8)+1
			case "VP8L":
				v := le.Uint32(h[21:])
				width, height = int64(v&16383)+1, int64((v>>14)&16383)+1
			case "VP8 ":
				width, height = int64(le.Uint16(h[26:])&16383), int64(le.Uint16(h[28:])&16383)
			}
		}
	} else {
		config, _, err := image.DecodeConfig(io.LimitReader(reader, 2<<20))
		if err != nil {
			return false
		}
		width, height = int64(config.Width), int64(config.Height)
	}
	return width > 0 && height > 0 && width <= limit/height
}

var supportedFormats = strings.Fields(`
	pdf mp4 webm epub txt mobi azw azw3 fb2 cbz chm md csv json jsonl yaml toml ini properties png jpg jpeg gif bmp webp
	java c h cc cpp cxx hpp hh hxx cs go py pyi js mjs cjs jsx ts mts cts tsx rs
	sh bash zsh sql html htm css
`)

var imageFormats = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "gif": true, "bmp": true, "webp": true,
}

func fileFormat(name string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
}

func detectImage(data []byte) string {
	switch kind := http.DetectContentType(data); kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return kind
	}
	return ""
}

func previewHeader(f *os.File) ([]byte, error) {
	var header [512]byte
	n, err := f.ReadAt(header[:], 0)
	if err != nil && err != io.EOF {
		return nil, err
	}
	return header[:n], nil
}
