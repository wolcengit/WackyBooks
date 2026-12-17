package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type videoPart struct {
	name     string
	size     int64
	duration float64
}
type videoPlaylist struct {
	parts                []videoPart
	children             []string
	init                 string
	format               string
	duration             float64
	archive, archiveType string
}

var errPlaylist = errors.New("无法读取本地播放列表或光盘主片")
var errHLS = errors.New("无法读取 M3U8，请确认本地列表和分片完整，且未使用网络地址、加密或字节范围")
var hlsMap = regexp.MustCompile("#EXT-X-MAP:URI=\"([^\"]+)\"$")
var hlsBandwidth = regexp.MustCompile("(?:[:,])BANDWIDTH=([0-9]+)")

// Never pass an untrusted playlist to a protocol handler. Open each segment
// under the authorized library root, ignoring remote and absolute references.
func localSegment(root *os.Root, parent, uri string) (string, error) {
	path, err := url.PathUnescape(uri)
	if err != nil || !filepath.IsLocal(path) || strings.ContainsAny(path, ":\\?#\x00") {
		return "", errPlaylist
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." || part != "." && ignoredLibraryDir(part) {
			return "", errPlaylist
		}
	}
	name := filepath.Join(filepath.Dir(parent), path)
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() {
		return "", errPlaylist
	}
	return name, nil
}

func localHLS(root *os.Root, name string, depth int) (videoPlaylist, error) {
	remaining := 32
	return readHLS(root, name, depth, &remaining)
}

func readHLS(root *os.Root, name string, depth int, remaining *int) (videoPlaylist, error) {
	p := videoPlaylist{format: "mpegts"}
	if depth > 3 || *remaining <= 0 {
		return p, errPlaylist
	}
	*remaining--
	f, err := root.Open(name)
	if err != nil {
		return p, err
	}
	data, err := io.ReadAll(io.LimitReader(f, 2<<20+1))
	f.Close()
	if err != nil || len(data) > 2<<20 {
		return p, errPlaylist
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	header, _, _ := strings.Cut(text, "\n")
	if strings.TrimSpace(header) != "#EXTM3U" {
		return p, errPlaylist
	}
	var duration float64
	type variant struct {
		path      string
		bandwidth int
	}
	var variants []variant
	var bandwidth int
	var master bool
	for raw := range strings.Lines(text) {
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXT-X-KEY:") && line != "#EXT-X-KEY:METHOD=NONE", strings.HasPrefix(line, "#EXT-X-BYTERANGE:"), strings.HasPrefix(line, "#EXT-X-SESSION-KEY:"):
			return p, errPlaylist
		case strings.HasPrefix(line, "#EXT-X-MAP:"):
			m := hlsMap.FindStringSubmatch(line)
			if master || len(m) != 2 || p.init != "" || len(p.parts) > 0 {
				return p, errPlaylist
			}
			p.init, err = localSegment(root, name, m[1])
			if err != nil || !slices.Contains([]string{"mp4", "m4s"}, fileFormat(p.init)) {
				return p, errPlaylist
			}
			p.format = "mp4"
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"):
			if bandwidth != 0 || duration != 0 || p.init != "" || len(p.parts) != 0 {
				return p, errPlaylist
			}
			master = true
			m := hlsBandwidth.FindStringSubmatch(line)
			if len(m) != 2 {
				return p, errPlaylist
			}
			bandwidth, err = strconv.Atoi(m[1])
			if err != nil || bandwidth <= 0 {
				return p, errPlaylist
			}
		case strings.HasPrefix(line, "#EXTINF:"):
			if master || duration != 0 {
				return p, errPlaylist
			}
			value, _, _ := strings.Cut(strings.TrimPrefix(line, "#EXTINF:"), ",")
			duration, err = strconv.ParseFloat(value, 64)
			if err != nil || math.IsNaN(duration) || duration <= 0 || duration > 86400 {
				return p, errPlaylist
			}
		case strings.HasPrefix(line, "#"):
		default:
			file, err := localSegment(root, name, line)
			if bandwidth > 0 {
				// Missing renditions need not invalidate a working local one.
				if err == nil && file != name && fileFormat(file) == "m3u8" {
					variants = append(variants, variant{file, bandwidth})
					p.children = append(p.children, file)
				}
				bandwidth = 0
				continue
			}
			if err != nil {
				return p, err
			}
			ext := fileFormat(file)
			if duration <= 0 || len(p.parts) >= 50000 || p.format == "mpegts" && ext != "ts" || p.format == "mp4" && ext != "m4s" && ext != "mp4" {
				return p, errPlaylist
			}
			p.parts = append(p.parts, videoPart{name: file, duration: duration})
			p.duration += duration
			duration = 0
		}
	}
	if len(variants) > 0 && len(p.parts) == 0 && duration == 0 && bandwidth == 0 {
		slices.SortStableFunc(variants, func(a, b variant) int { return b.bandwidth - a.bandwidth })
		for _, v := range variants {
			if *remaining <= 0 {
				break
			}
			if child, err := readHLS(root, v.path, depth+1, remaining); err == nil {
				child.children = append(child.children, p.children...)
				return child, nil
			}
		}
	}
	if len(p.parts) == 0 || duration != 0 || bandwidth != 0 || len(variants) != 0 {
		return p, errPlaylist
	}
	return p, nil
}

var discStream = regexp.MustCompile("(?i)^(?:.*/)?BDMV/STREAM/[0-9]{5}\\.m2ts$")
var dvdStream = regexp.MustCompile("(?i)^(?:.*/)?VIDEO_TS/VTS_([0-9]{2})_[1-9]\\.VOB$")

// Group DVD title-set VOBs, excluding menu VOBs. On Blu-ray prefer the
// largest stream when the disc does not expose a usable main playlist.
func mainFeature(files []videoPart) videoPlaylist {
	var best videoPlaylist
	var maxSize int64
	groups := map[string][]videoPart{}
	for _, part := range files {
		if discStream.MatchString(part.name) && part.size > maxSize {
			best = videoPlaylist{parts: []videoPart{part}, format: "mpegts"}
			maxSize = part.size
		} else if m := dvdStream.FindStringSubmatch(part.name); m != nil {
			key := filepath.Dir(part.name) + "/" + m[1]
			groups[key] = append(groups[key], part)
		}
	}
	for _, group := range groups {
		var total int64
		for _, part := range group {
			total += part.size
		}
		if total > maxSize {
			slices.SortFunc(group, func(a, b videoPart) int { return strings.Compare(a.name, b.name) })
			best = videoPlaylist{parts: group, format: "vob"}
			maxSize = total
		}
	}
	return best
}

func discISO(ctx context.Context, f *os.File) (videoPlaylist, error) {
	bin, err := exec.LookPath("7zz")
	if err != nil {
		bin, err = exec.LookPath("7z")
	}
	if err != nil {
		return videoPlaylist{}, errors.New("播放 ISO 需要 7-Zip")
	}
	for _, kind := range []string{"-tUdf", "-tIso"} {
		data, err := mediaOutput(ctx, 12*time.Second, 8<<20, f, bin, "l", "-slt", "-ba", "-sccUTF-8", kind, "--", "/proc/self/fd/0")
		if err != nil {
			continue
		}
		var files []videoPart
		var name string
		for raw := range strings.Lines(string(data)) {
			line := strings.TrimRight(raw, "\r\n")
			if v, ok := strings.CutPrefix(line, "Path = "); ok {
				name = v
			}
			if v, ok := strings.CutPrefix(line, "Size = "); ok && name != "" {
				size, err := strconv.ParseInt(v, 10, 64)
				if err == nil && size > 0 && size <= 1<<40 && filepath.IsLocal(name) {
					files = append(files, videoPart{name: name, size: size})
				}
				name = ""
			}
		}
		p := isoPlaylist(ctx, f, bin, kind, files)
		if len(p.parts) == 0 {
			p = mainFeature(files)
		}
		if len(p.parts) > 0 {
			p.archive = bin
			p.archiveType = kind
			return p, nil
		}
	}
	return videoPlaylist{}, errPlaylist
}

// Probes may wait for a worker while their input pipe is already open. Bound
// auxiliary 7-Zip processes independently to avoid blocking ffprobe itself.
var archiveReaders = make(chan struct{}, cap(videoTranscodes)+cap(videoRemuxes)+cap(mediaWorkers))

func (p videoPlaylist) pipe(ctx context.Context, b Book, iso *os.File, start float64) (*os.File, func(), float64, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, nil, 0, err
	}
	ctx, cancel := context.WithCancel(ctx)
	parts := p.parts
	if p.format == "mpegts" || p.init != "" {
		for len(parts) > 1 && parts[0].duration > 0 && start >= parts[0].duration {
			start -= parts[0].duration
			parts = parts[1:]
		}
	}
	if p.init != "" {
		parts = append([]videoPart{{name: p.init}}, parts...)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer writer.Close()
		if p.archive != "" {
			select {
			case archiveReaders <- struct{}{}:
				defer func() { <-archiveReaders }()
			case <-ctx.Done():
				return
			}
		}
		for _, part := range parts {
			if ctx.Err() != nil {
				return
			}
			if p.archive != "" {
				cmd := exec.CommandContext(ctx, p.archive, "x", "-so", "-spd", "-ssc", p.archiveType, "--", "/proc/self/fd/0", part.name)
				cmd.Stdin = iso
				cmd.Stdout = writer
				if cmd.Run() != nil {
					return
				}
			} else {
				seg := Book{root: b.root, Path: part.name}
				f, err := seg.open()
				if err != nil {
					return
				}
				st, err := f.Stat()
				if err == nil && st.Mode().IsRegular() {
					_, err = io.Copy(writer, f)
				} else {
					err = errPlaylist
				}
				f.Close()
				if err != nil {
					return
				}
			}
		}
	}()
	return reader, func() { cancel(); reader.Close(); <-done }, start, nil
}

type videoSource struct {
	file     *os.File
	format   string
	pipe     bool
	duration float64
}

func (src videoSource) input(start float64) []string {
	args := videoInput(src.format)
	if src.pipe {
		// Pipes must be trimmed on output, after all subtitle inputs.
		args[1] = "pipe"
		return append(args, "-i", "pipe:0")
	}
	if start > 0 {
		args = append(args, "-ss", strconv.FormatFloat(start, 'f', 6, 64))
	}
	return append(args, "-i", "/proc/self/fd/0")
}

func openVideoSource(ctx context.Context, b Book, f *os.File, start float64) (videoSource, func(), float64, error) {
	src := videoSource{file: f, format: b.Format}
	var p videoPlaylist
	var err error
	switch b.Format {
	case "m3u8":
		root, e := os.OpenRoot(b.root)
		if e != nil {
			return src, nil, 0, errPlaylist
		}
		p, err = localHLS(root, b.Path, 0)
		root.Close()
		if err != nil {
			return src, nil, 0, errHLS
		}
	case "iso":
		p, err = discISO(ctx, f)
	case "bdmv":
		p = folderPlaylist(b)
		if len(p.parts) == 0 || (len(p.parts) == 1 && p.parts[0].name == b.Path) {
			return src, func() {}, start, nil
		}
	default:
		return src, func() {}, start, nil
	}
	if err != nil {
		return src, nil, 0, err
	}
	if p.duration > 0 && start >= p.duration {
		return src, nil, 0, fmt.Errorf("超出播放时长")
	}
	stream, closeStream, remaining, err := p.pipe(ctx, b, f, start)
	return videoSource{file: stream, format: p.format, pipe: true, duration: p.duration}, closeStream, remaining, err
}
