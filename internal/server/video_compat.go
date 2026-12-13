package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"time"
)

var videoTranscodes = make(chan struct{}, 1)

// The caller has already checked library access and opened a regular file under its root.
func serveCompatibleMP4(w http.ResponseWriter, r *http.Request, file *os.File) {
	start, err := strconv.ParseUint(r.URL.Query().Get("start"), 10, 32)
	if err != nil {
		fail(w, 400, "无效的播放位置")
		return
	}
	logFields(w, slog.Bool("transcode", true), slog.Uint64("start_seconds", start))
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		logFailure(w, "ffmpeg_missing", err)
		fail(w, 503, "服务器未安装 FFmpeg")
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "video/mp4")
		return
	}
	select {
	case videoTranscodes <- struct{}{}:
		defer func() { <-videoTranscodes }()
	default:
		fail(w, 429, "兼容播放繁忙，请稍后再试")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Hour)
	defer cancel()
	// Reopen the descriptor as a seekable input, including MP4s with moov at EOF.
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-loglevel", "error", "-filter_threads", "1",
		"-protocol_whitelist", "file", "-f", "mov", "-enable_drefs", "0", "-threads", "2",
		"-ss", strconv.FormatUint(start, 10), "-i", "/proc/self/fd/0", "-map", "0:V:0", "-map", "0:a:0?",
		"-map_metadata", "-1", "-map_chapters", "-1", "-vf", "scale=w='min(iw,1280)':h='min(ih,720)':force_original_aspect_ratio=decrease:force_divisible_by=2",
		"-c:v", "libx264", "-threads", "2", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-g", "48",
		"-c:a", "aac", "-ac", "2", "-movflags", "+frag_keyframe+empty_moov+default_base_moof", "-f", "mp4", "pipe:1")
	cmd.Stdin = file
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		logFailure(w, "ffmpeg_start", err)
		fail(w, 503, "无法启动兼容播放")
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Accept-Ranges", "none")
	w.Header().Set("X-Accel-Buffering", "no")
	n, copyErr := io.Copy(w, out)
	if copyErr != nil {
		cancel()
	}
	if err := cmd.Wait(); r.Context().Err() == nil && (err != nil || n == 0) {
		logFailure(w, "ffmpeg_transcode", err)
		if n == 0 {
			fail(w, 422, "无法转码该视频")
		}
	}
}
