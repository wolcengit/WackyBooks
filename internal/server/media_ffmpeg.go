package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"time"
)

func mediaInput(demuxer string) []string {
	args := []string{"-protocol_whitelist", "file", "-f", demuxer}
	if demuxer == "mov" {
		args = append(args, "-enable_drefs", "0")
	}
	return args
}

var mediaWorkers = make(chan struct{}, 3)

// Bound both the output and the number of concurrent probe/subtitle processes.
func mediaOutput(ctx context.Context, timeout time.Duration, limit int64, input io.Reader, program string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case mediaWorkers <- struct{}{}:
		defer func() { <-mediaWorkers }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Stdin = input
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(out, limit+1))
	if err != nil || int64(len(data)) > limit {
		cancel()
		_ = cmd.Wait()
		return nil, fmt.Errorf("invalid %s output", program)
	}
	return data, cmd.Wait()
}

// Reserve capacity before launching auxiliary processes such as ISO extraction.
func reserveStream(w http.ResponseWriter, slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
		fail(w, 429, "兼容播放繁忙，请稍后再试")
		return false
	}
}

func streamMedia(w http.ResponseWriter, r *http.Request, file *os.File, mime string, args []string, extra ...*os.File) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		logFailure(w, "ffmpeg_missing", err)
		fail(w, 503, "服务器未安装 FFmpeg")
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", mime)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	cmd.Stdin = file
	cmd.ExtraFiles = extra
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		logFailure(w, "ffmpeg_start", err)
		fail(w, 503, "无法启动兼容播放")
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Accept-Ranges", "none")
	w.Header().Set("X-Accel-Buffering", "no")
	n, copyErr := io.Copy(w, out)
	if copyErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if artifact, ok := w.(*artifactWriter); ok && (waitErr != nil || n == 0 || copyErr != nil) {
		if artifact.err == nil {
			artifact.WriteHeader(http.StatusUnprocessableEntity)
		}
		return
	}
	if err := waitErr; r.Context().Err() == nil && (err != nil || n == 0) {
		logFailure(w, "ffmpeg_transcode", err)
		if n == 0 {
			fail(w, 422, "无法转码该媒体")
		}
	}
}
