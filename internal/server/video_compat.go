package server

import (
	"encoding/binary"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
)

var videoRemuxes = make(chan struct{}, 3)
var videoTranscodes = make(chan struct{}, 1)

func bitmapInput(b Book, id string) (string, []string, []*os.File, error) {
	if strings.HasPrefix(id, "s") {
		index, err := strconv.ParseUint(id[1:], 10, 16)
		return "0:s:" + strconv.FormatUint(index, 10), nil, nil, err
	}
	tracks := b.sidecarTracks()
	i := slices.IndexFunc(tracks, func(t videoTrack) bool { return t.ID == id && t.Bitmap })
	if i < 0 {
		return "", nil, nil, errPlaylist
	}
	names := []string{tracks[i].sideFile}
	args := mediaInput(subtitleFormats[tracks[i].Codec])
	if tracks[i].Codec == "idx" {
		names = append(names, tracks[i].subFile)
		args = append(args, "-sub_name", "/proc/self/fd/4")
	}
	var files []*os.File
	for _, name := range names {
		side := Book{root: b.root, Path: name}
		f, err := side.open()
		if err != nil {
			return "", nil, files, err
		}
		files = append(files, f)
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() || st.Size() > 256<<20 {
			return "", nil, files, errPlaylist
		}
	}
	if tracks[i].Codec == "sup" {
		// FFmpeg rebases a standalone SUP to its first PTS. Restore the
		// original 90 kHz clock so the first caption is not shown at zero.
		var header [6]byte
		if _, err := files[0].ReadAt(header[:], 0); err != nil || string(header[:2]) != "PG" {
			return "", nil, files, errPlaylist
		}
		pts := float64(binary.BigEndian.Uint32(header[2:])) / 90000
		args = append(args, "-itsoffset", strconv.FormatFloat(pts, 'f', 6, 64))
	}
	return "1:s:0", append(args, "-i", "/proc/self/fd/3"), files, nil
}

func serveCompatibleMP4(w http.ResponseWriter, r *http.Request, file *os.File, b Book) {
	q := r.URL.Query()
	start, err := strconv.ParseUint(q.Get("start"), 10, 32)
	if err != nil {
		fail(w, 400, "无效的播放位置")
		return
	}
	mode, hdr, subtitle := q.Get("compat"), q.Get("tone"), q.Get("bitmap")
	if mode != "1" && mode != "remux" && mode != "audio" || hdr != "" && hdr != "PQ" && hdr != "HLG" || mode != "1" && (hdr != "" || subtitle != "") {
		fail(w, 400, "无效的播放模式")
		return
	}
	audio := "0:a:0?"
	if q.Has("audio") {
		index, err := strconv.ParseUint(q.Get("audio"), 10, 16)
		if err != nil {
			fail(w, 400, "无效的音轨")
			return
		}
		audio = "0:a:" + strconv.FormatUint(index, 10)
	}
	delay := 0.0
	if q.Has("delay") {
		delay, err = strconv.ParseFloat(q.Get("delay"), 64)
		if err != nil || math.IsNaN(delay) || math.Abs(delay) > 60 {
			fail(w, 400, "无效的字幕延迟")
			return
		}
	}
	var sub string
	var extra []*os.File
	var subArgs []string
	if subtitle != "" {
		sub, subArgs, extra, err = bitmapInput(b, subtitle)
		for _, f := range extra {
			defer f.Close()
		}
		if err != nil {
			fail(w, 400, "无效的图片字幕")
			return
		}
	}
	slots := videoRemuxes
	if mode == "1" {
		slots = videoTranscodes
	}
	if !reserveStream(w, slots) {
		return
	}
	src, closeSource, remaining, err := openVideoSource(r.Context(), b, file, float64(start))
	if err != nil {
		<-slots
		fail(w, 422, err.Error())
		return
	}
	defer closeSource()
	// An output-side seek with stream copy can discard every remaining
	// video packet when the target lies after the last keyframe.
	if src.pipe && remaining > 0 && mode != "1" {
		<-slots
		mode, slots = "1", videoTranscodes
		if !reserveStream(w, slots) {
			return
		}
	}
	defer func() { <-slots }()
	logFields(w, slog.String("playback_mode", mode), slog.Uint64("start_seconds", start))

	args := []string{"-nostdin", "-loglevel", "error", "-filter_threads", "1", "-filter_complex_threads", "1", "-threads", "2"}
	args = append(args, src.input(remaining)...)
	if len(subArgs) > 0 {
		// Independent subtitle timestamps refer to the original, unsliced movie.
		delay -= float64(start)
		if src.pipe {
			delay += remaining
		}
		args = append(args, subArgs...)
	}
	if src.pipe && remaining > 0 {
		args = append(args, "-ss", strconv.FormatFloat(remaining, 'f', 6, 64))
	}
	if mode == "1" {
		encoder := videoEncoder()
		if q.Get("software") == "1" {
			encoder = "cpu"
		}
		logFields(w, slog.String("encoder", encoder))
		opts, pixel, codec := encoderArgs(encoder)
		args = append(opts, args...)
		filters := videoScale + "," + pixel
		video := "[0:V:0]"
		if hdr != "" {
			// Convert the picture before overlaying SDR subtitle pixels.
			if sub != "" {
				video += toneFilter(hdr) + "[sdr];[sdr]"
			} else {
				filters = toneFilter(hdr) + "," + filters
			}
			args = append(args, "-color_primaries", "bt709", "-color_trc", "bt709", "-colorspace", "bt709")
		}
		if sub != "" {
			graph := fmt.Sprintf("[%s]setpts=PTS%+.6f/TB[sub];%s[sub]overlay=eof_action=pass:repeatlast=0,%s[v]", sub, delay, video, filters)
			args = append(args, "-filter_complex", graph, "-map", "[v]")
		} else {
			args = append(args, "-map", "0:V:0", "-vf", filters)
		}
		args = append(args, codec...)
		args = append(args, "-g", "48")
	} else {
		args = append(args, "-map", "0:V:0", "-c:v", "copy")
	}
	args = append(args, "-map", audio, "-map_metadata", "-1", "-map_chapters", "-1")
	if mode == "remux" {
		args = append(args, "-c:a", "copy")
		if media.Video[src.format].Demuxer == "mpegts" {
			args = append(args, "-bsf:a", "aac_adtstoasc")
		}
	} else {
		args = append(args, "-c:a", "aac", "-ac", "2")
	}
	args = append(args, "-movflags", "+frag_keyframe+empty_moov+default_base_moof", "-f", "mp4", "pipe:1")
	streamMedia(w, r, src.file, "video/mp4", args, extra...)
}
