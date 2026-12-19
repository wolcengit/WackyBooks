package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func videoRequest(t *testing.T, b Book, action, query string, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", "/api/book/1/"+action+"?"+query, nil)
	r.SetPathValue("action", action)
	w := httptest.NewRecorder()
	serveBook(w, r, b)
	if w.Code != status {
		t.Fatalf("%s %s: got %d, want %d: %.200s", action, query, w.Code, status, w.Body.String())
	}
	return w
}

func TestVideoScan(t *testing.T) {
	s := aiFixture(t)
	root := t.TempDir()
	if _, err := s.db.Exec("UPDATE libraries SET directory=?,kind='video',formats='mp4,webm'", root); err != nil {
		t.Fatal(err)
	}
	var err error
	s.state, err = loadSettings(s.db)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.state.Libraries[0].Formats, videoFormats) {
		t.Fatal(s.state.Libraries)
	}
	ts := make([]byte, 188*6)
	for i := range 6 {
		ts[i*188] = 0x47
	}
	mts := make([]byte, 192*5)
	for i := range 5 {
		mts[i*192+4] = 0x47
	}
	for name, data := range map[string][]byte{
		"one.MKV": {}, "two.avi": {}, "one.srt": {}, "one.zh.ass": {},
		"code.ts": []byte("const x = 2;"), "tv.ts": ts,
		"code.mts": []byte("export const y = 3;"), "cam.MTS": mts,
	} {
		if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.scanScope(1, &scanStats{logger: slog.Default()}, nil); err != nil {
		t.Fatal(err)
	}
	if len(s.books) != 4 {
		t.Fatal(s.books)
	}
	for _, format := range []string{"mkv", "avi", "mpegts", "avchd"} {
		raw := aiRequest(t, s, "admin", "GET", "catalog?view=video&format="+format, nil, 200)
		var result struct{ Books []shelfBook }
		if json.Unmarshal([]byte(raw), &result) != nil || len(result.Books) != 1 || result.Books[0].Format != format {
			t.Fatal(raw)
		}
	}
}

func TestVideoSidecars(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	b := Book{root: t.TempDir(), Path: "片名.mkv", Format: "mkv"}
	data, err := txtEncodings["GB18030"].NewEncoder().Bytes([]byte("1\r\n00:00:02,000 --> 00:00:04,500\r\n你好世界\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{b.Path: []byte("video"), "片名.zh-CN.SRT": data, "片名.vtt": []byte("WEBVTT\n\n"), "片名2.srt": data, "其他.srt": data, "片名.jpg": {}} {
		if err := os.WriteFile(filepath.Join(b.root, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("其他.srt", filepath.Join(b.root, "片名.link.srt")); err != nil {
		t.Fatal(err)
	}
	var info videoInfo
	if err := json.Unmarshal(videoRequest(t, b, "video", "", 200).Body.Bytes(), &info); err != nil || len(info.Subtitles) != 2 {
		t.Fatal(err, info)
	}
	w := videoRequest(t, b, "subtitle", "track="+url.QueryEscape("f:片名.zh-CN.SRT"), 200)
	if w.Header().Get("Content-Type") != "text/vtt; charset=utf-8" || !strings.Contains(w.Body.String(), "00:00:02.000 --> 00:00:04.500\n你好世界") {
		t.Fatal(w.Body)
	}
	for _, name := range []string{"其他.srt", "片名.link.srt", "../片名.vtt", "片名2.srt"} {
		videoRequest(t, b, "subtitle", "track="+url.QueryEscape("f:"+name), 404)
	}
	videoRequest(t, b, "subtitle", "track=s-1", 400)
	videoRequest(t, b, "file", "compat=audio&start=0&audio=-1", 400)
	videoRequest(t, b, "file", "compat=unknown&start=0", 400)
	if got := videoRequest(t, b, "file", "preview=1", 200).Header().Get("Content-Type"); got != "video/x-matroska" {
		t.Fatal(got)
	}
}

func TestVideoFFmpeg(t *testing.T) {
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
	b := Book{root: t.TempDir(), Path: "video.mkv", Format: "mkv"}
	sub := filepath.Join(b.root, "embedded.srt")
	if err := os.WriteFile(sub, []byte("1\n00:00:00,000 --> 00:00:01,000\n字幕\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=size=64x64:duration=2", "-f", "lavfi", "-i", "sine=duration=2", "-i", sub, "-c:v", "libx264", "-threads", "1", "-c:a", "aac", "-c:s", "srt", filepath.Join(b.root, b.Path))
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("FFmpeg fixture unavailable: %s %v", data, err)
	}
	var info videoInfo
	if err := json.Unmarshal(videoRequest(t, b, "video", "", 200).Body.Bytes(), &info); err != nil || info.Video != "h264" || info.Duration < 2 || len(info.Audio) != 1 || len(info.Subtitles) != 1 {
		t.Fatal(err, info)
	}
	if !strings.Contains(videoRequest(t, b, "subtitle", "track=s0", 200).Body.String(), "字幕") {
		t.Fatal("missing embedded cue")
	}
	for _, mode := range []string{"1", "audio", "remux"} {
		w := videoRequest(t, b, "file", "compat="+mode+"&start=0&audio=0", 200)
		if !bytes.Contains(w.Body.Bytes(), []byte("moof")) || !bytes.Contains(w.Body.Bytes(), []byte("mdat")) {
			t.Fatal(mode, w.Body.Len())
		}
	}
}

func TestNativeSubtitleShift(t *testing.T) {
	in := []byte("WEBVTT\n\n00:12.010 --> 00:00:13.210 align:start\nHello\n")
	if out := string(shiftVTT(in, -11000)); out != "WEBVTT\n\n00:00:01.010 --> 00:00:02.210 align:start\nHello\n" {
		t.Fatal(out)
	}
}
