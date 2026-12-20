package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfflineHDRToneMapping(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("FFmpeg unavailable")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("FFprobe unavailable")
	}
	filters, err := exec.Command(ffmpeg, "-hide_banner", "-filters").Output()
	if err != nil || !strings.Contains(string(filters), " zscale ") {
		t.Skip("FFmpeg zscale unavailable")
	}
	encoders, err := exec.Command(ffmpeg, "-hide_banner", "-encoders").Output()
	if err != nil || !strings.Contains(string(encoders), " libx265 ") {
		t.Skip("FFmpeg HEVC fixture encoder unavailable")
	}
	t.Setenv("WACKY_VIDEO_ENCODER", "cpu")
	for _, tc := range []struct{ mode, transfer string }{{"PQ", "smpte2084"}, {"HLG", "arib-std-b67"}} {
		t.Run(tc.mode, func(t *testing.T) {
			root := t.TempDir()
			book := Book{Format: "mp4", Path: "hdr.mp4", root: root}
			source := filepath.Join(root, book.Path)
			args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=s=96x64:r=12:d=1", "-vf", "format=yuv420p10le",
				"-threads", "1", "-c:v", "libx265", "-x265-params", "pools=none:frame-threads=1:log-level=error",
				"-pix_fmt", "yuv420p10le", "-color_primaries", "bt2020", "-colorspace", "bt2020nc", "-color_trc", tc.transfer, source}
			if out, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
				t.Fatalf("create HDR fixture: %v: %s", err, out)
			}
			request := func(action, query string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(http.MethodGet, "/api/book/1/"+action+query, nil)
				r.SetPathValue("action", action)
				w := httptest.NewRecorder()
				serveBook(w, r, book)
				return w
			}
			probe := request("video", "")
			var info videoInfo
			if err := json.Unmarshal(probe.Body.Bytes(), &info); err != nil || info.HDR != tc.mode {
				t.Fatal(probe.Code, probe.Body.String())
			}
			params := "?compat=1&software=1&start=0&tone=" + tc.mode
			online := request("file", params)
			offline := awaitArtifact(t, func() *httptest.ResponseRecorder { return request("file", params+"&offline=1") })
			for name, result := range map[string]*httptest.ResponseRecorder{"online": online, "offline": offline} {
				if result.Code != 200 || result.Header().Get("Content-Type") != "video/mp4" {
					t.Fatal(name, result.Code, result.Body.String())
				}
				out := filepath.Join(root, name+".mp4")
				if err := os.WriteFile(out, result.Body.Bytes(), 0600); err != nil {
					t.Fatal(err)
				}
				color, err := exec.Command(ffprobe, "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=pix_fmt,color_transfer,color_space,color_primaries", "-of", "default=nw=1", out).CombinedOutput()
				if err != nil || !strings.Contains(string(color), "pix_fmt=yuv420p\n") || strings.Count(string(color), "=bt709") != 3 {
					t.Fatalf("%s %s: %v %s", tc.mode, name, err, color)
				}
				if err = exec.Command(ffmpeg, "-v", "error", "-i", out, "-frames:v", "1", "-f", "null", "-").Run(); err != nil {
					t.Fatal(name, err)
				}
			}
		})
	}
}
