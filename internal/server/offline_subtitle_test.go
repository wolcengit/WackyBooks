package server

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A PGS caption consisting of one white rectangle on a small video canvas.
func sampleBitmapSubtitle() []byte {
	var sup bytes.Buffer
	segment := func(sec uint32, tag byte, body []byte) {
		sup.WriteString("PG")
		_ = binary.Write(&sup, binary.BigEndian, sec*90000)
		_ = binary.Write(&sup, binary.BigEndian, uint32(0))
		sup.WriteByte(tag)
		_ = binary.Write(&sup, binary.BigEndian, uint16(len(body)))
		sup.Write(body)
	}
	segment(1, 0x16, []byte{0, 96, 0, 64, 16, 0, 0, 128, 0, 0, 1, 0, 0, 0, 0, 0, 32, 0, 40})
	segment(1, 0x17, []byte{1, 0, 0, 0, 0, 0, 0, 96, 0, 64})
	segment(1, 0x14, []byte{0, 0, 0, 16, 128, 128, 0, 1, 235, 128, 128, 255})
	pixels := bytes.Repeat([]byte{0, 0xa0, 1, 0, 0}, 12)
	segment(1, 0x15, append([]byte{0, 0, 0, 192, 0, 0, byte(len(pixels) + 4), 0, 32, 0, 12}, pixels...))
	segment(1, 0x80, nil)
	segment(2, 0x16, []byte{0, 96, 0, 64, 16, 0, 1, 0, 0, 0, 0})
	segment(2, 0x80, nil)
	return sup.Bytes()
}

func TestOfflineBitmapSubtitlePlayback(t *testing.T) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil || exec.Command(bin, "-version").Run() != nil {
		t.Skip("FFmpeg not available")
	}
	t.Setenv("WACKY_VIDEO_ENCODER", "cpu")
	root := t.TempDir()
	book := Book{Format: "mp4", Path: "clip.mp4", root: root}
	if out, err := exec.Command(bin, "-v", "error", "-f", "lavfi", "-i", "color=black:s=96x64:r=12:d=4", "-threads", "1", "-c:v", "libx264", filepath.Join(root, book.Path)).CombinedOutput(); err != nil {
		t.Fatalf("create clip: %v %s", err, out)
	}
	if err = os.WriteFile(filepath.Join(root, "clip.sup"), sampleBitmapSubtitle(), 0600); err != nil {
		t.Fatal(err)
	}
	request := func(delay string) *httptest.ResponseRecorder {
		q := url.Values{"compat": {"1"}, "start": {"0"}, "offline": {"1"}, "software": {"1"}, "bitmap": {"f:clip.sup"}, "delay": {delay}}
		r := httptest.NewRequest(http.MethodGet, "/api/book/1/file?"+q.Encode(), nil)
		r.SetPathValue("action", "file")
		w := httptest.NewRecorder()
		serveBook(w, r, book)
		return w
	}
	frame := func(path, at string) byte {
		t.Helper()
		out, err := exec.Command(bin, "-v", "error", "-ss", at, "-i", path, "-frames:v", "1", "-vf", "crop=2:2:40:44", "-pix_fmt", "gray", "-threads", "1", "-f", "rawvideo", "-").Output()
		if err != nil || len(out) != 4 {
			t.Fatalf("read frame at %s: %v (%d bytes)", at, err, len(out))
		}
		return out[0]
	}
	for _, tc := range []struct{ delay, before, during, after string }{{"0", "0.5", "1.5", "2.5"}, {"1", "1.5", "2.5", "3.5"}, {"-0.5", "0.25", "0.75", "2"}} {
		result := awaitArtifact(t, func() *httptest.ResponseRecorder { return request(tc.delay) })
		if result.Code != 200 {
			t.Fatal(tc.delay, result.Code, result.Body.String())
		}
		path := filepath.Join(t.TempDir(), "offline.mp4")
		if err = os.WriteFile(path, result.Body.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		a, b, c := frame(path, tc.before), frame(path, tc.during), frame(path, tc.after)
		if a > 45 || b < 180 || c > 45 {
			t.Fatalf("delay %s at %s/%s/%s: %d/%d/%d", tc.delay, tc.before, tc.during, tc.after, a, b, c)
		}
	}
}
