package server

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

var audioTranscodes = make(chan struct{}, 3)

func audioInput(f *os.File, format string) []string {
	demuxer := media.Audio[format].Demuxer
	if format == "mpc" {
		var marker [4]byte
		if _, err := f.ReadAt(marker[:], 0); err == nil && string(marker[:]) == "MPCK" {
			demuxer = "mpc8"
		}
	}
	return mediaInput(demuxer)
}

type audioProbe struct {
	audioTags
	Codec   string
	Seconds float64
	Picture bool
}

func probeAudio(ctx context.Context, f *os.File, format string) audioProbe {
	args := append([]string{"-v", "error"}, audioInput(f, format)...)
	args = append(args, "-show_entries", "format=duration:format_tags=title,artist,album,genre,disc,track,album_artist:stream=codec_type,codec_name,duration:stream_disposition=attached_pic:stream_tags=title,artist,album,genre,disc,track,album_artist", "-of", "json", "/proc/self/fd/0")
	data, err := mediaOutput(ctx, 8*time.Second, 1<<20, f, "ffprobe", args...)
	if err != nil {
		return audioProbe{}
	}
	type metadata struct {
		Duration string
		Tags     map[string]string
	}
	var probe struct {
		Format  metadata
		Streams []struct {
			metadata
			Type        string `json:"codec_type"`
			Codec       string `json:"codec_name"`
			Disposition struct {
				Attached int `json:"attached_pic"`
			}
		}
	}
	if json.Unmarshal(data, &probe) != nil {
		return audioProbe{}
	}
	var result audioProbe
	tags := map[string]string{}
	merge := func(m metadata) {
		if result.Seconds == 0 {
			if n, err := strconv.ParseFloat(m.Duration, 64); err == nil && n > 0 && n <= 31536000 {
				result.Seconds = n
			}
		}
		for k, v := range m.Tags {
			key := strings.ToLower(k)
			if tags[key] == "" {
				tags[key] = audioText(v)
			}
		}
	}
	merge(probe.Format)
	for _, stream := range probe.Streams {
		if stream.Type == "audio" && result.Codec == "" {
			result.Codec = stream.Codec
			merge(stream.metadata)
		}
		if stream.Disposition.Attached == 1 {
			result.Picture = true
		}
	}
	number := func(key string) int {
		n, _, _ := strings.Cut(tags[key], "/")
		v, _ := strconv.ParseUint(strings.TrimSpace(n), 10, 31)
		return int(v)
	}
	result.Title, result.Artist, result.Album, result.Genre = tags["title"], tags["artist"], tags["album"], tags["genre"]
	if result.Artist == "" {
		result.Artist = tags["album_artist"]
	}
	result.Track, result.Disc = number("track"), number("disc")
	return result
}

func serveCompatibleAudio(w http.ResponseWriter, r *http.Request, f *os.File, format string, offset, limit float64) {
	q := r.URL.Query()
	if limit > 0 && !q.Has("compat") {
		q.Set("compat", "flac")
		q.Set("start", "0")
	}
	start, err := strconv.ParseFloat(q.Get("start"), 64)
	if err != nil || math.IsNaN(start) || start < 0 || start > 31536000 || limit > 0 && start >= limit {
		fail(w, 400, "无效的播放位置")
		return
	}
	args := append([]string{"-nostdin", "-v", "error", "-threads", "1"}, audioInput(f, format)...)
	args = append(args, "-ss", strconv.FormatFloat(start+offset, 'f', 6, 64), "-i", "/proc/self/fd/0", "-map", "0:a:0", "-map_metadata", "-1", "-map_chapters", "-1", "-threads", "1")
	if limit > 0 {
		args = append(args, "-t", strconv.FormatFloat(limit-start, 'f', 6, 64))
	}
	var mime string
	switch q.Get("compat") {
	case "mp3":
		mime = "audio/mpeg"
		args = append(args, "-c:a", "libmp3lame", "-b:a", "192k", "-ac", "2", "-ar", "44100", "-write_xing", "0", "-f", "mp3")
	case "flac":
		mime = "audio/flac"
		args = append(args, "-c:a", "flac", "-compression_level", "2", "-f", "flac")
	default:
		fail(w, 400, "无效的音频模式")
		return
	}
	if !reserveStream(w, audioTranscodes) {
		return
	}
	defer func() { <-audioTranscodes }()
	streamMedia(w, r, f, mime, append(args, "pipe:1"))
}
