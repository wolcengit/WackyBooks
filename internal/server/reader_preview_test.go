package server

import "testing"

func TestFileFormat(t *testing.T) {
	formats := map[string]bool{
		"book.PDF":      true,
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
