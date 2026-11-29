package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var supportedFormats = strings.Fields(`
	pdf mp4 webm epub txt mobi azw azw3 fb2 cbz md csv json jsonl yaml toml ini properties png jpg jpeg gif bmp webp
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
