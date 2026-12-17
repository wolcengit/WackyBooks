package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func transportStream(root *os.Root, name string) bool {
	f, err := root.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	var data [5 * 204]byte
	n, _ := io.ReadFull(f, data[:])
	for _, size := range []int{188, 192, 204} {
		offset := 0
		if size == 192 {
			offset = 4
		}
		if n < 5*size {
			continue
		}
		synced := true
		for i := range 5 {
			if data[offset+i*size] != 0x47 {
				synced = false
				break
			}
		}
		if synced {
			return true
		}
	}
	return false
}

// Pin the demuxer and use the already opened file, including for seekable input.
func videoInput(format string) []string {
	return mediaInput(media.Video[format].Demuxer)
}

type videoTrack struct {
	sideFile, subFile string
	ID                string
	Label             string
	Codec             string
	Default           bool
	Bitmap            bool
}
type videoInfo struct {
	Streamed         bool
	HDR              string
	Encoder          string
	Duration         float64
	Video            string
	Audio, Subtitles []videoTrack
}

func probeVideo(ctx context.Context, src videoSource) videoInfo {
	info := videoInfo{Streamed: src.pipe, Duration: src.duration}
	args := append([]string{"-v", "error"}, src.input(0)...)
	args = append(args, "-show_entries", "format=duration:stream=codec_type,codec_name,color_transfer:stream_tags=language,title:stream_disposition=attached_pic,default", "-of", "json")
	data, err := mediaOutput(ctx, 8*time.Second, 1<<20, src.file, "ffprobe", args...)
	if err != nil {
		return info
	}
	var probe struct {
		Format  struct{ Duration string }
		Streams []struct {
			Transfer    string `json:"color_transfer"`
			Type        string `json:"codec_type"`
			Codec       string `json:"codec_name"`
			Tags        struct{ Language, Title string }
			Disposition struct {
				Attached int `json:"attached_pic"`
				Default  int
			}
		}
	}
	if json.Unmarshal(data, &probe) != nil {
		return info
	}
	info.Duration, _ = strconv.ParseFloat(probe.Format.Duration, 64)
	if src.duration > 0 {
		info.Duration = src.duration
	}
	subtitleIndex := 0
	for _, s := range probe.Streams {
		track := videoTrack{Codec: s.Codec, Label: strings.TrimSpace(s.Tags.Language + " " + s.Tags.Title), Default: s.Disposition.Default == 1}
		switch s.Type {
		case "video":
			if info.Video == "" && s.Disposition.Attached == 0 {
				info.Video = s.Codec
				switch s.Transfer {
				case "smpte2084":
					info.HDR = "PQ"
				case "arib-std-b67":
					info.HDR = "HLG"
				}
			}
		case "audio":
			track.ID = strconv.Itoa(len(info.Audio))
			info.Audio = append(info.Audio, track)
		case "subtitle":
			track.ID = "s" + strconv.Itoa(subtitleIndex)
			subtitleIndex++
			switch s.Codec {
			case "hdmv_pgs_subtitle", "dvd_subtitle", "dvb_subtitle", "xsub":
				track.Bitmap = true
				info.Subtitles = append(info.Subtitles, track)
			case "subrip", "ass", "ssa", "webvtt", "mov_text", "text":
				info.Subtitles = append(info.Subtitles, track)
			}
		}
	}
	return info
}

func serveVideoInfo(w http.ResponseWriter, r *http.Request, b Book, f *os.File) {
	src, closeSource, _, err := openVideoSource(r.Context(), b, f, 0)
	if err != nil {
		fail(w, 422, err.Error())
		return
	}
	defer closeSource()
	info := probeVideo(r.Context(), src)
	info.Encoder = videoEncoder()
	info.Subtitles = append(b.sidecarTracks(), info.Subtitles...)
	reply(w, info)
}
