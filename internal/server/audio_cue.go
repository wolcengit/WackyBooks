package server

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type cueTrack struct {
	audioTags
	start float64
	sheet string
}

// Only match audio files already found by the library scan.
func readCue(root *os.Root, name string) map[string][]cueTrack {
	f, err := root.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil || len(data) > 1<<20 {
		return nil
	}
	enc, skip := detectTXT(data, "", false)
	data, err = txtEncodings[enc].NewDecoder().Bytes(data[skip:])
	if err != nil {
		return nil
	}
	tracks := map[string][]cueTrack{}
	var file, artist, album string
	var current *cueTrack
	last := 0
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value := strings.Trim(strings.TrimSpace(line[len(fields[0]):]), "\"")
		switch strings.ToUpper(fields[0]) {
		case "FILE":
			if len(fields) < 3 {
				return nil
			}
			value = strings.Trim(strings.TrimSpace(strings.TrimSuffix(value, fields[len(fields)-1])), "\"")
			if value == "" || filepath.Base(value) != value || strings.Contains(value, "\\") {
				return nil
			}
			file = filepath.Join(filepath.Dir(name), value)
			current = nil
		case "TRACK":
			if len(fields) != 3 || !strings.EqualFold(fields[2], "AUDIO") || file == "" {
				return nil
			}
			number, err := strconv.Atoi(fields[1])
			if err != nil || number <= last || number > 999 {
				return nil
			}
			last = number
			tracks[file] = append(tracks[file], cueTrack{audioTags: audioTags{Track: number, Album: album, Artist: artist}, start: -1, sheet: name})
			current = &tracks[file][len(tracks[file])-1]
		case "TITLE":
			if current == nil {
				album = value
			} else {
				current.Title = value
			}
		case "PERFORMER":
			if current == nil {
				artist = value
			} else {
				current.Artist = value
			}
		case "INDEX":
			if fields[1] != "01" && fields[1] != "1" {
				continue
			}
			if current == nil || current.start >= 0 || len(fields) != 3 {
				return nil
			}
			clock := strings.Split(fields[2], ":")
			if len(clock) != 3 {
				return nil
			}
			m, em := strconv.ParseUint(clock[0], 10, 32)
			s, es := strconv.ParseUint(clock[1], 10, 8)
			frame, ef := strconv.ParseUint(clock[2], 10, 8)
			if em != nil || es != nil || ef != nil || m > 525600 || s >= 60 || frame >= 75 {
				return nil
			}
			current.start = float64(m*60+s) + float64(frame)/75
		}
	}
	for _, list := range tracks {
		for i, t := range list {
			if t.start < 0 || i > 0 && list[i-1].start >= t.start {
				return nil
			}
		}
	}
	return tracks
}

// Prefer the exact spelling. A CUE copied from a case-insensitive file
// system can also match a unique file in its own directory.
func (a *audioScan) loadCues(ctx context.Context, sheets, files []string) error {
	if len(sheets) == 0 {
		return nil
	}
	exact := make(map[string]bool)
	folded := make(map[string]string)
	fold := func(name string) string {
		return filepath.Join(filepath.Dir(name), strings.ToLower(filepath.Base(name)))
	}
	for _, file := range files {
		if !isAudioFormat(fileFormat(file)) || isMIDI(fileFormat(file)) {
			continue
		}
		exact[file] = true
		key := fold(file)
		if _, ok := folded[key]; ok {
			folded[key] = ""
		} else {
			folded[key] = file
		}
	}
	for _, sheet := range sheets {
		if err := ctx.Err(); err != nil {
			return err
		}
		for source, tracks := range readCue(a.root, sheet) {
			if !exact[source] {
				source = folded[fold(source)]
			}
			if source != "" && a.cues[source] == nil {
				a.cues[source] = tracks
			}
		}
	}
	return nil
}

// The physical file cannot also be a directory, so these keys cannot collide
// with other tracks in the same scan. Keep the extension for format filtering.
func cueKey(source string, track int) string {
	return fmt.Sprintf("%s/#%03d%s", source, track, filepath.Ext(source))
}

func (a *audioScan) splitCue(e audioEntry, tracks []cueTrack) {
	for i, t := range tracks {
		part := e
		part.source = e.path
		part.path = cueKey(e.path, t.Track)
		part.cueStart = t.start
		end := e.seconds
		if i+1 < len(tracks) {
			end = tracks[i+1].start
		}
		part.seconds = end - t.start
		part.Track = t.Track
		part.Title = t.Title
		if part.Title == "" {
			part.Title = fmt.Sprintf("%s · %02d", e.Title, t.Track)
		}
		if t.Artist != "" {
			part.Artist = t.Artist
		}
		if t.Album != "" {
			part.Album = t.Album
		}
		delete(a.remaining, part.path)
		a.changed = append(a.changed, part)
	}
	a.count += len(tracks) - 1
}
