package server

import (
	"bytes"
	"image"
	"image/png"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCueFileMatching(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, tc := range []struct {
		source, stamp, want string
		files               []string
	}{
		{"SONG.flac", "00:02:15", "Song.FLAC", []string{"Song.FLAC", "other/song.flac"}},
		{"SONG.flac", "00:02:15", "", []string{"Song.FLAC", "song.flac"}},
		{"song.flac", "00:02:15", "song.flac", []string{"Song.FLAC", "song.flac"}},
		{"song.flac", "00:02:15bad", "", []string{"song.flac"}},
		{"song.flac", "00:02:75", "", []string{"song.flac"}},
		{"song.mid", "00:02:15", "", []string{"song.mid"}},
	} {
		body := "FILE \"" + tc.source + "\" WAVE\n TRACK 01 AUDIO\n INDEX 1 " + tc.stamp + "\n"
		if err := os.WriteFile(filepath.Join(dir, "album.cue"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		a := &audioScan{root: root, cues: map[string][]cueTrack{}}
		if err := a.loadCues(t.Context(), []string{"album.cue"}, tc.files); err != nil {
			t.Fatal(err)
		}
		if tc.want == "" && len(a.cues) != 0 || tc.want != "" && (len(a.cues) != 1 || len(a.cues[tc.want]) != 1 || a.cues[tc.want][0].start != 2.2) {
			t.Errorf("%+v: got %+v", tc, a.cues)
		}
	}
}

func TestMediaScanSidecars(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ts := strings.Repeat("G"+strings.Repeat("x", 187), 6)
	write("standalone.ts", ts)
	write("low/part.ts", ts)
	write("high/part.ts", ts)
	write("low/list.m3u8", "#EXTM3U\n#EXTINF:3,\npart.ts\n")
	write("high/list.m3u8", "#EXTM3U\n#EXTINF:4,\npart.ts\n")
	write("broken.m3u8", "#EXTM3U\n#EXTINF:2,\nmissing.ts\n")
	write("network.m3u8", "#EXTM3U\n#EXTINF:2,\nhttps://example.invalid/a.ts\n")
	write("main.m3u8", "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=900\nmain.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=800\nbroken.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=100\nlow/list.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=500\nhigh/list.m3u8\n")
	write("Movie/BDMV/STREAM/00001.m2ts", ts)
	write("Movie/BDMV/STREAM/00001.json", `{"Title":"Stream","Description":"Details"}`)
	write("Movie/Movie.json", `{"Title":"Film"}`)
	write("Movie/Movie.zh.srt", "1\n00:00:01,000 --> 00:00:02,000\n你好\n")
	write("Movie/BDMV/STREAM/00001.en.vtt", "WEBVTT\n\n")
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	write("Movie/Movie.png", cover.String())
	s := aiFixture(t)
	if _, err := s.db.Exec("UPDATE libraries SET directory=?,kind='mixed',formats='bdmv,m2ts,m3u8,mpegts,png,json'", dir); err != nil {
		t.Fatal(err)
	}
	var err error
	s.state, err = loadSettings(s.db)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.scanScope(1, &scanStats{logger: slog.Default()}, nil); err != nil {
		t.Fatal(err)
	}
	if err = s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	if len(s.books) != 3 {
		t.Fatal(s.books)
	}
	byName := map[string]Book{}
	for _, b := range s.books {
		byName[b.Title] = b
	}
	if byName["standalone"].Format != "mpegts" || byName["main"].Format != "m3u8" {
		t.Fatal(byName)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	p, err := localHLS(root, "main.m3u8", 0)
	if err != nil || p.duration != 4 || p.parts[0].name != "high/part.ts" {
		t.Fatal(p, err)
	}
	b := byName["Film"]
	if b.Format != "bdmv" || b.Description != "Details" || len(b.sidecarTracks()) != 2 {
		t.Fatal(b, b.sidecarTracks())
	}
	if !bytes.Equal(videoRequest(t, b, "cover", "", 200).Body.Bytes(), cover.Bytes()) {
		t.Fatal("wrong cover after index restore")
	}
	if got := videoRequest(t, b, "subtitle", "track=f:Movie.zh.srt", 200).Body.String(); !strings.Contains(got, "你好") {
		t.Fatal(got)
	}
}

func TestLocalHLSSeek(t *testing.T) {
	if testing.Short() {
		t.Skip("media integration")
	}
	if _, err := os.Stat("/proc/self/fd"); err != nil {
		t.Skip(err)
	}
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip(err)
		}
	}
	for _, kind := range []string{"mpegts", "fmp4"} {
		t.Run(kind, func(t *testing.T) {
			b := Book{root: t.TempDir(), Path: "movie.m3u8", Format: "m3u8"}
			cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=size=160x90:rate=24:duration=6", "-f", "lavfi", "-i", "sine=duration=6", "-c:v", "libx264", "-threads", "1", "-g", "72", "-c:a", "aac", "-f", "hls", "-hls_time", "3", "-hls_segment_type", kind, b.Path)
			cmd.Dir = b.root
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Skipf("create HLS fixture: %v %s", err, out)
			}
			for _, mode := range []string{"remux", "audio"} {
				data := videoRequest(t, b, "file", "compat="+mode+"&start=5&software=1", 200).Body.Bytes()
				probe := exec.Command("ffprobe", "-v", "error", "-count_packets", "-show_entries", "stream=codec_name,nb_read_packets", "-of", "csv=p=0", "pipe:0")
				probe.Stdin = bytes.NewReader(data)
				out, err := probe.Output()
				if err != nil {
					t.Fatal(err)
				}
				counts := map[string]int{}
				for _, line := range strings.Fields(string(out)) {
					codec, n, _ := strings.Cut(line, ",")
					counts[codec], _ = strconv.Atoi(n)
				}
				if counts["h264"] < 22 || counts["h264"] > 28 || counts["aac"] < 40 || counts["aac"] > 52 {
					t.Fatalf("%s bad final second: %s", mode, out)
				}
			}
			videoRequest(t, b, "file", "compat=remux&start=10", 422)
			videoTranscodes <- struct{}{}
			func() {
				defer func() { <-videoTranscodes }()
				videoRequest(t, b, "file", "compat=remux&start=5", 429)
			}()
			if len(videoTranscodes) != 0 || len(videoRemuxes) != 0 {
				t.Fatal("stream slot leak")
			}
		})
	}
}
