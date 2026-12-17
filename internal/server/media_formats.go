package server

import (
	_ "embed"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

type mediaFormat struct {
	MIME, Demuxer, Extension string
	NativeTags               bool
}

// The Vue client imports the same registry at build time.
//
//go:embed media_formats.json
var mediaJSON []byte

type mediaRegistry struct {
	Audio, Video                        map[string]mediaFormat
	Books, Comics, Images, Office, Text []string
}

var media = func() mediaRegistry {
	var registry mediaRegistry
	if err := json.Unmarshal(mediaJSON, &registry); err != nil {
		panic(err)
	}
	return registry
}()

var audioFormats = slices.Sorted(maps.Keys(media.Audio))
var videoFormats = slices.Sorted(maps.Keys(media.Video))
var videoSQL = "('" + strings.Join(videoFormats, "','") + "')"

// Audio is indexed separately from books and previews.
var supportedFormats = slices.Concat(media.Books, media.Comics, media.Images, media.Office, media.Text, videoFormats)
var libraryFormats = map[string][]string{
	"books": media.Books, "comics": media.Comics, "music": audioFormats, "video": videoFormats, "images": media.Images,
}
var imageFormats = func() map[string]bool {
	formats := make(map[string]bool)
	for _, f := range media.Images {
		formats[f] = true
	}
	return formats
}()
var imageSQL = "('" + strings.Join(media.Images, "','") + "')"

func downloadOnly(format string) bool {
	return slices.Contains(media.Office, format) || (format != "cbz" && slices.Contains(media.Comics, format))
}

// TypeScript and transport streams share these extensions.
var transportFormats = func() map[string]string {
	formats := map[string]string{}
	for name, t := range media.Video {
		if t.Extension != "" {
			formats[t.Extension] = name
		}
	}
	return formats
}()

func isVideo(format string) bool       { _, ok := media.Video[format]; return ok }
func isAudioFormat(format string) bool { _, ok := media.Audio[format]; return ok }
