package server

import (
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var playlistName = regexp.MustCompile("(?i)^[0-9]{5}\\.mpls$")

// MPLS PlayItems use 45 kHz timestamps. Only resolve clip IDs against the
// STREAM directory already enumerated for this disc. Ignore alternate angles.
func parseMPLS(data []byte, clips map[string]videoPart) videoPlaylist {
	var empty videoPlaylist
	if len(data) < 20 || string(data[:4]) != "MPLS" {
		return empty
	}
	be := binary.BigEndian
	offset := int64(be.Uint32(data[8:]))
	if offset < 20 || offset+10 > int64(len(data)) {
		return empty
	}
	end := offset + 4 + int64(be.Uint32(data[offset:]))
	if end > int64(len(data)) || end < offset+10 {
		return empty
	}
	count := int(be.Uint16(data[offset+6:]))
	if count == 0 || count > 2048 {
		return empty
	}
	p := videoPlaylist{format: "mpegts"}
	items := data[offset+10 : end]
	for range count {
		if len(items) < 2 {
			return empty
		}
		size := int(be.Uint16(items))
		if size < 20 || size+2 > len(items) {
			return empty
		}
		item := items[2 : 2+size]
		items = items[2+size:]
		clip, ok := clips[string(item[:5])]
		if !ok || string(item[5:9]) != "M2TS" {
			return empty
		}
		in, out := be.Uint32(item[12:]), be.Uint32(item[16:])
		if out <= in {
			return empty
		}
		clip.duration = float64(out-in) / 45000
		p.duration += clip.duration
		if p.duration > 43200 {
			return empty
		}
		p.parts = append(p.parts, clip)
	}
	return p
}

func discPlaylists(files []videoPart, read func(videoPart) []byte) videoPlaylist {
	clips := map[string]videoPart{}
	for _, f := range files {
		if fileFormat(f.name) == "m2ts" && len(filepath.Base(f.name)) == 10 {
			clips[filepath.Base(f.name)[:5]] = f
		}
	}
	var best videoPlaylist
	if len(clips) == 0 {
		return best
	}
	var total int64
	for _, f := range files {
		if !playlistName.MatchString(filepath.Base(f.name)) || f.size < 20 || f.size > 1<<20 {
			continue
		}
		total += f.size
		if total > 16<<20 {
			break
		}
		p := parseMPLS(read(f), clips)
		if p.duration > best.duration {
			best = p
		}
	}
	return best
}

func folderPlaylist(b Book) videoPlaylist {
	root, err := os.OpenRoot(b.root)
	if err != nil {
		return videoPlaylist{}
	}
	defer root.Close()
	stream := filepath.Dir(b.Path)
	base := filepath.Dir(stream)
	var files []videoPart
	for _, dir := range []string{stream, filepath.Join(base, "PLAYLIST"), filepath.Join(base, "playlist")} {
		f, err := root.Open(dir)
		if err != nil {
			continue
		}
		entries, _ := f.ReadDir(8192)
		f.Close()
		for _, e := range entries {
			if !e.Type().IsRegular() {
				continue
			}
			name := filepath.Join(dir, e.Name())
			if dir == stream {
				if fileFormat(name) == "m2ts" {
					files = append(files, videoPart{name: name})
				}
			} else if playlistName.MatchString(e.Name()) {
				if st, err := e.Info(); err == nil {
					files = append(files, videoPart{name: name, size: st.Size()})
				}
			}
		}
	}
	return discPlaylists(files, func(part videoPart) []byte {
		f, err := root.Open(part.name)
		if err != nil {
			return nil
		}
		defer f.Close()
		data, _ := io.ReadAll(io.LimitReader(f, 1<<20))
		return data
	})
}

func isoPlaylist(ctx context.Context, f *os.File, bin, kind string, files []videoPart) videoPlaylist {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var entries []videoPart
	for _, entry := range files {
		dir := strings.ToUpper(filepath.ToSlash(filepath.Dir(entry.name)))
		if discStream.MatchString(entry.name) || dir == "BDMV/PLAYLIST" {
			entries = append(entries, entry)
		}
	}
	return discPlaylists(entries, func(part videoPart) []byte {
		if ctx.Err() != nil {
			return nil
		}
		data, _ := mediaOutput(ctx, 2*time.Second, 1<<20, f, bin, "x", "-so", "-spd", "-ssc", kind, "--", "/proc/self/fd/0", part.name)
		return data
	})
}

// Disc sidecars are commonly stored next to BDMV, named after its parent.
// Keep the numeric stream's own sidecars as a fallback.
func (b Book) discSidecarBase() string {
	if b.Format != "bdmv" {
		return ""
	}
	bdmv := filepath.Dir(filepath.Dir(b.Path))
	if !strings.EqualFold(filepath.Base(bdmv), "BDMV") {
		return ""
	}
	dir := filepath.Dir(bdmv)
	return filepath.Join(dir, filepath.Base(filepath.Join(b.root, dir)))
}
