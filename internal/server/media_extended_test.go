package server

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestLocalHLS(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("first part.ts", "one")
	write("next.ts", "two")
	write("part.m3u8", "#EXTM3U\n#EXTINF:3.5,\nfirst%20part.ts\n#EXTINF:4,\nnext.ts\n#EXT-X-ENDLIST\n")
	write("main.m3u8", "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=5000\npart.m3u8\n")
	p, err := localHLS(root, "main.m3u8", 0)
	if err != nil || p.duration != 7.5 || len(p.parts) != 2 || len(p.children) != 1 {
		t.Fatal(p, err)
	}
	f, closePipe, start, err := p.pipe(t.Context(), Book{root: dir}, nil, 4)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	closePipe()
	if err != nil || start != 0.5 || string(data) != "two" {
		t.Fatal(start, string(data), err)
	}
	for _, body := range []string{"#EXTINF:5,\n../next.ts", "#EXTINF:2,\nhttps://example.org/file.ts", "#EXTINF:NaN,\nnext.ts", "#EXT-X-KEY:METHOD=AES-128\n#EXTINF:1,\nnext.ts", "#EXT-X-STREAM-INF:BANDWIDTH=1\ninvalid.m3u8"} {
		write("invalid.m3u8", "#EXTM3U\n"+body+"\n")
		if _, err := localHLS(root, "invalid.m3u8", 0); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestDiscSelection(t *testing.T) {
	p := mainFeature([]videoPart{{name: "VIDEO_TS/VTS_01_0.VOB", size: 200}, {name: "VIDEO_TS/VTS_02_1.VOB", size: 80}, {name: "VIDEO_TS/VTS_01_2.VOB", size: 50}, {name: "VIDEO_TS/VTS_01_1.VOB", size: 50}})
	if len(p.parts) != 2 || p.parts[0].name != "VIDEO_TS/VTS_01_1.VOB" {
		t.Fatal(p)
	}
	data := make([]byte, 40+10+2*22)
	be := binary.BigEndian
	copy(data, "MPLS0200")
	be.PutUint32(data[8:], 40)
	be.PutUint32(data[40:], 50)
	be.PutUint16(data[46:], 2)
	clips := map[string]videoPart{}
	for i, id := range []string{"00002", "00001"} {
		item := data[50+i*22:]
		be.PutUint16(item, 20)
		copy(item[2:], id+"M2TS")
		be.PutUint32(item[14:], 45000)
		be.PutUint32(item[18:], 180000)
		clips[id] = videoPart{name: id + ".m2ts"}
	}
	p = parseMPLS(data, clips)
	if p.duration != 6 || len(p.parts) != 2 || p.parts[0].name != "00002.m2ts" {
		t.Fatal(p)
	}
	for i := range len(data) {
		if len(parseMPLS(data[:i], clips).parts) != 0 {
			t.Fatal(i)
		}
	}
}

func TestCueScan(t *testing.T) {
	if testing.Short() {
		t.Skip("media integration")
	}
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip(err)
		}
	}
	if _, err := os.Stat("/proc/self/fd"); err != nil {
		t.Skip(err)
	}
	s := aiFixture(t)
	dir := t.TempDir()
	if _, err := s.db.Exec("UPDATE libraries SET kind='music',directory=?", dir); err != nil {
		t.Fatal(err)
	}
	var err error
	s.state, err = loadSettings(s.db)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=3:sample_rate=44100", filepath.Join(dir, "song.wav"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("fixture: %s %v", out, err)
	}
	cue := filepath.Join(dir, "album.cue")
	body := "PERFORMER \"Artist\"\nTITLE \"Album\"\nFILE \"song.wav\" WAVE\n TRACK 01 AUDIO\n TITLE \"One\"\n INDEX 01 00:00:00\n TRACK 02 AUDIO\n TITLE \"Two\"\n INDEX 01 00:01:15\n"
	if err := os.WriteFile(cue, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	scan := func() []audioItem {
		t.Helper()
		if err := s.scanScope(1, &scanStats{logger: slog.Default()}, nil); err != nil {
			t.Fatal(err)
		}
		raw := aiRequest(t, s, "admin", "GET", "audio?view=tracks&kind=music&format=wav", nil, 200)
		var result struct{ Items []audioItem }
		if err := json.Unmarshal([]byte(raw), &result); err != nil {
			t.Fatal(err)
		}
		return result.Items
	}
	items := scan()
	if len(items) != 2 || !items[0].Cue || items[0].Seconds != 1.2 || items[1].Title != "Two" || items[1].Seconds != 1.8 || items[1].Artist != "Artist" {
		t.Fatal(items)
	}
	id := strconv.FormatInt(items[1].ID, 10)
	aiRequest(t, s, "admin", "POST", "audio/progress?id="+id, map[string]float64{"Position": 0.3, "Duration": 1.8}, 200)
	if err := s.checkAvailability(1, &scanStats{logger: slog.Default()}, nil); err != nil {
		t.Fatal(err)
	}
	items = scan()
	if len(items) != 2 || items[1].Position != 0.3 {
		t.Fatal(items)
	}
	url := "audio/file?id=" + id
	aiRequest(t, s, "admin", "GET", url+"&compat=flac&start=1.9", nil, 400)
	flac := aiRequest(t, s, "admin", "GET", url+"&compat=flac&start=0.8", nil, 200)
	decoder := exec.Command("ffmpeg", "-v", "error", "-i", "pipe:0", "-f", "s16le", "pipe:1")
	decoder.Stdin = strings.NewReader(flac)
	pcm, err := decoder.Output()
	if err != nil || len(pcm) != 88200 {
		t.Fatal(len(pcm), err)
	}
	if err := os.WriteFile(cue, []byte(strings.Replace(body, "00:01:15", "00:00:00", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if items = scan(); len(items) != 1 || items[0].Cue {
		t.Fatal(items)
	}
}

func TestMIDIRender(t *testing.T) {
	if testing.Short() || soundFont() == "" {
		t.Skip("no test soundfont")
	}
	if _, err := exec.LookPath("fluidsynth"); err != nil {
		t.Skip(err)
	}
	if _, err := os.Stat("/proc/self/fd"); err != nil {
		t.Skip(err)
	}
	data, _ := hex.DecodeString("4d546864000000060000000100604d54726b0000001000c00000903c688f00803c0000ff2f00")
	f, err := os.CreateTemp(t.TempDir(), "*.mid")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/api/audio/file?id=1", nil)
	r.Header.Set("Range", "bytes=0-99")
	w := httptest.NewRecorder()
	serveMIDI(w, r, f)
	if w.Code != 206 || w.Body.Len() != 100 || !bytes.HasPrefix(w.Body.Bytes(), []byte("RIFF")) {
		t.Fatal(w.Code, w.Body)
	}
}

func TestBitmapSidecars(t *testing.T) {
	b := Book{root: t.TempDir(), Path: "film.mkv", Format: "mkv"}
	for _, name := range []string{b.Path, "film.zh.sup", "film.idx", "film.SUB", "film.en.idx", "other.sup"} {
		if err := os.WriteFile(filepath.Join(b.root, name), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tracks := b.sidecarTracks()
	if len(tracks) != 2 || !tracks[0].Bitmap || !tracks[1].Bitmap {
		t.Fatal(tracks)
	}
	for _, query := range []string{"compat=1&start=0&bitmap=f:other.sup", "compat=1&start=0&bitmap=s0&delay=NaN", "compat=remux&start=0&tone=PQ", "compat=1&start=0&tone=bad"} {
		videoRequest(t, b, "file", query, 400)
	}
}

func TestEncoderFallback(t *testing.T) {
	t.Setenv("WACKY_VIDEO_DEVICE", filepath.Join(t.TempDir(), "no-device"))
	t.Setenv("WACKY_VIDEO_ACCEL", "vaapi")
	if got := detectVideoEncoder(); got != "cpu" {
		t.Fatalf("missing device selected %s", got)
	}
	t.Setenv("WACKY_VIDEO_ACCEL", "cpu")
	if got := detectVideoEncoder(); got != "cpu" {
		t.Fatalf("forced CPU selected %s", got)
	}
}

func TestToneMappingWithBitmap(t *testing.T) {
	if testing.Short() {
		t.Skip("media integration")
	}
	if _, err := os.Stat("/proc/self/fd"); err != nil {
		t.Skip(err)
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip(err)
	}
	filters, err := exec.Command("ffmpeg", "-hide_banner", "-filters").Output()
	if err != nil || !bytes.Contains(filters, []byte(" zscale ")) || !bytes.Contains(filters, []byte(" tonemap ")) {
		t.Skip("requires FFmpeg with zscale and tonemap")
	}
	// A 160x40 white PGS rectangle at (80,100), visible from 0.5s to 4.5s.
	sup, err := hex.DecodeString("50470000afc800000000160013014000f0100000800000010000000000500064" +
		"50470000afc80000000017000a01000050006400a00028" +
		"50470000afc80000000014000c0000001080800001eb8080ff" +
		"50470000afc8000000001500fb000000c00000f400a00028" + strings.Repeat("00c0a0010000", 40) +
		"50470000afc800000000800000504700062e080000000016000b014000f010000100000000504700062e0800000000800000")
	if err != nil {
		t.Fatal(err)
	}
	for hdr, transfer := range map[string]string{"PQ": "smpte2084", "HLG": "arib-std-b67"} {
		t.Run(hdr, func(t *testing.T) {
			b := Book{root: t.TempDir(), Path: "hdr.mp4", Format: "mp4"}
			if err := os.WriteFile(filepath.Join(b.root, "hdr.sup"), sup, 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=size=320x240:duration=5", "-vf", "setparams=color_primaries=bt2020:color_trc="+transfer+":colorspace=bt2020nc", "-c:v", "libx264", "-threads", "1", "-color_trc", transfer, "-color_primaries", "bt2020", "-colorspace", "bt2020nc", filepath.Join(b.root, b.Path))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Skipf("fixture: %s %v", out, err)
			}
			var info videoInfo
			if err := json.Unmarshal(videoRequest(t, b, "video", "", 200).Body.Bytes(), &info); err != nil || info.HDR != hdr || len(info.Subtitles) != 1 || !info.Subtitles[0].Bitmap {
				t.Fatal(err, info)
			}
			data := videoRequest(t, b, "file", "compat=1&software=1&start=0&tone="+hdr+"&bitmap=f:hdr.sup&delay=1", 200).Body.Bytes()
			probe := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=color_transfer,color_primaries,color_space", "-of", "csv=p=0", "pipe:0")
			probe.Stdin = bytes.NewReader(data)
			if out, err := probe.Output(); err != nil || strings.Count(string(out), "bt709") != 3 {
				t.Fatal(err, string(out))
			}
			// The delayed overlay should be absent at 1.24s and white at 2s.
			decoder := exec.Command("ffmpeg", "-v", "error", "-i", "pipe:0", "-vf", "select=eq(n\\,31)+eq(n\\,50),crop=10:10:140:120", "-vsync", "0", "-pix_fmt", "gray", "-f", "rawvideo", "pipe:1")
			decoder.Stdin = bytes.NewReader(data)
			pixels, err := decoder.Output()
			if err != nil || len(pixels) < 200 || pixels[0] > 20 || pixels[100] < 230 {
				t.Fatalf("incorrect subtitle timing or color, decoded %d bytes: %v", len(pixels), err)
			}
		})
	}
}
