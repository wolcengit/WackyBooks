package server

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const subtitleLimit = 8 << 20

// Convert SRT timestamps without requiring FFmpeg for direct playback.
var srtTiming = regexp.MustCompile(`(?m)^[ \t]*(\d{2,}:\d{2}:\d{2})[,.](\d{3})[ \t]*-->[ \t]*(\d{2,}:\d{2}:\d{2})[,.](\d{3})[^\n]*$`)

var subtitleFormats = map[string]string{"vtt": "webvtt", "srt": "srt", "ass": "ass", "ssa": "ass", "sup": "sup", "idx": "vobsub"}

// A sidecar ID is a directory entry discovered for this video. Never open a
// request path directly, even if it looks like a subtitle file.
func (b Book) sidecarTracks() []videoTrack {
	root, err := os.OpenRoot(b.root)
	if err != nil {
		return nil
	}
	defer root.Close()
	bases := b.sidecarBases()
	slices.Reverse(bases)
	tracks := subtitleFiles(root, bases[0])
	if len(bases) > 1 {
		seen := make(map[string]bool, len(tracks))
		for _, track := range tracks {
			seen[track.ID] = true
		}
		for _, track := range subtitleFiles(root, bases[1]) {
			if !seen[track.ID] {
				tracks = append(tracks, track)
			}
		}
	}
	return tracks
}

func subtitleFiles(root *os.Root, base string) []videoTrack {
	folder := filepath.Dir(base)
	dir, err := root.Open(folder)
	if err != nil {
		return nil
	}
	defer dir.Close()
	base = filepath.Base(base)
	var tracks []videoTrack
	for {
		entries, err := dir.ReadDir(128)
		for _, e := range entries {
			name := e.Name()
			format := fileFormat(name)
			if !e.Type().IsRegular() || subtitleFormats[format] == "" {
				continue
			}
			stem := strings.TrimSuffix(name, filepath.Ext(name))
			if len(stem) < len(base) || !strings.EqualFold(stem[:len(base)], base) {
				continue
			}
			label := stem[len(base):]
			if label != "" && !strings.HasPrefix(label, ".") {
				continue
			}
			info, statErr := e.Info()
			bitmap := format == "sup" || format == "idx"
			var subFile string
			if format == "idx" {
				for _, suffix := range []string{".sub", ".SUB"} {
					st, err := root.Lstat(filepath.Join(folder, stem+suffix))
					if err == nil && st.Mode().IsRegular() && st.Size() <= 256<<20 {
						subFile = filepath.Join(folder, stem+suffix)
						break
					}
				}
				if subFile == "" {
					continue
				}
			}
			if statErr != nil || !info.Mode().IsRegular() || !bitmap && info.Size() > subtitleLimit || info.Size() > 256<<20 {
				continue
			}
			tracks = append(tracks, videoTrack{ID: "f:" + name, Label: strings.TrimPrefix(label, "."), Codec: format, Bitmap: bitmap, sideFile: filepath.Join(folder, name), subFile: subFile})
		}
		if err != nil {
			break
		}
	}
	slices.SortFunc(tracks, func(a, b videoTrack) int { return strings.Compare(a.ID, b.ID) })
	return tracks
}

func serveSubtitle(w http.ResponseWriter, r *http.Request, b Book, video *os.File) {
	id := r.URL.Query().Get("track")
	args := []string{"-nostdin", "-loglevel", "error"}
	var input io.Reader = video
	if strings.HasPrefix(id, "f:") {
		tracks := b.sidecarTracks()
		i := slices.IndexFunc(tracks, func(t videoTrack) bool { return t.ID == id })
		if i < 0 || tracks[i].Bitmap {
			fail(w, 404, "找不到字幕")
			return
		}
		sidecar := b
		sidecar.Path = tracks[i].sideFile
		f, err := sidecar.open()
		if err != nil {
			fail(w, 404, "无法打开字幕")
			return
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, subtitleLimit+1))
		if err != nil || len(data) > subtitleLimit {
			fail(w, 422, "无法读取字幕")
			return
		}
		sample := data[:min(len(data), 65536)]
		encoding, skip := detectTXT(sample, "", len(sample) < len(data))
		data, err = txtEncodings[encoding].NewDecoder().Bytes(data[skip:])
		if err != nil {
			fail(w, 422, "无法解码字幕")
			return
		}
		if tracks[i].Codec == "srt" {
			data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
			data = bytes.ReplaceAll(data, []byte("\r"), []byte("\n"))
			if !srtTiming.Match(data) {
				fail(w, 422, "无法识别 SRT 时间轴")
				return
			}
			data = srtTiming.ReplaceAll(data, []byte("$1.$2 --> $3.$4"))
			writeVTT(w, r, append([]byte("WEBVTT\n\n"), data...))
			return
		}
		if tracks[i].Codec == "vtt" {
			writeVTT(w, r, data)
			return
		}
		input = bytes.NewReader(data)
		args = append(args, "-protocol_whitelist", "pipe", "-f", subtitleFormats[tracks[i].Codec], "-i", "pipe:0")
	} else {
		index, err := strconv.ParseUint(strings.TrimPrefix(id, "s"), 10, 16)
		if err != nil || !strings.HasPrefix(id, "s") {
			fail(w, 400, "无效的字幕轨道")
			return
		}
		src, closeSource, _, err := openVideoSource(r.Context(), b, video, 0)
		if err != nil {
			fail(w, 422, err.Error())
			return
		}
		defer closeSource()
		input = src.file
		args = append(args, src.input(0)...)
		args = append(args, "-map", "0:s:"+strconv.FormatUint(index, 10))
	}
	args = append(args, "-c:s", "webvtt", "-f", "webvtt", "pipe:1")
	data, err := mediaOutput(r.Context(), 90*time.Second, subtitleLimit, input, "ffmpeg", args...)
	if err != nil {
		logFailure(w, "subtitle_conversion", err)
		fail(w, 422, "字幕转换失败")
		return
	}
	writeVTT(w, r, data)
}

// Native transcodes start at zero while sidecar timestamps refer to the source.
var cueTimes = regexp.MustCompile(`(?m)^(?:[0-9]{2,6}:)?[0-9]{2}:[0-9]{2}\.[0-9]{3}[ \t]+-->[ \t]+(?:[0-9]{2,6}:)?[0-9]{2}:[0-9]{2}\.[0-9]{3}`)

func shiftVTT(data []byte, shift int64) []byte {
	if shift == 0 {
		return data
	}
	adjust := func(value string) string {
		var stamp int64
		parts := strings.Split(value, ".")
		for _, unit := range strings.Split(parts[0], ":") {
			n, _ := strconv.ParseInt(unit, 10, 64)
			stamp = stamp*60 + n
		}
		fraction, _ := strconv.ParseInt(parts[1], 10, 64)
		stamp = max(0, stamp*1000+fraction+shift)
		return fmt.Sprintf("%02d:%02d:%02d.%03d", stamp/3600000, stamp/60000%60, stamp/1000%60, stamp%1000)
	}
	return cueTimes.ReplaceAllFunc(data, func(line []byte) []byte {
		pair := strings.Fields(string(line))
		return []byte(adjust(pair[0]) + " --> " + adjust(pair[2]))
	})
}
func writeVTT(w http.ResponseWriter, r *http.Request, data []byte) {
	if q := r.URL.Query(); q.Has("shiftMs") {
		delta, err := strconv.ParseInt(q.Get("shiftMs"), 10, 64)
		if err != nil || delta > 60000 || delta < -31536000000 {
			fail(w, 400, "字幕时间偏移无效")
			return
		}
		data = shiftVTT(data, delta)
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	offlineBytes(w, r, data)
}
