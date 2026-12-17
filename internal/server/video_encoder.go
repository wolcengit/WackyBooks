package server

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// A listed FFmpeg encoder may not have a usable device in the container.
// Run a one-frame smoke test once per server process.
var videoEncoder = sync.OnceValue(detectVideoEncoder)

func detectVideoEncoder() string {
	mode := strings.ToLower(os.Getenv("WACKY_VIDEO_ACCEL"))
	candidates := []string{mode}
	if mode == "" || mode == "auto" {
		candidates = nil
		if _, err := os.Stat(vaapiDevice()); err == nil {
			candidates = append(candidates, "vaapi", "qsv")
		}
		if _, err := os.Stat("/dev/nvidia0"); err == nil {
			candidates = append(candidates, "nvenc")
		}
	}
	for _, name := range candidates {
		if name != "vaapi" && name != "qsv" && name != "nvenc" {
			continue
		}
		opts, filter, codec := encoderArgs(name)
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		args := append(opts, "-v", "error", "-f", "lavfi", "-i", "color=s=320x240", "-frames:v", "1", "-vf", filter)
		args = append(args, codec...)
		err := exec.CommandContext(ctx, "ffmpeg", append(args, "-f", "null", "-")...).Run()
		cancel()
		if err == nil {
			return name
		}
	}
	return "cpu"
}

func vaapiDevice() string {
	if d := os.Getenv("WACKY_VIDEO_DEVICE"); d != "" {
		return d
	}
	return "/dev/dri/renderD128"
}

func encoderArgs(name string) ([]string, string, []string) {
	switch name {
	case "vaapi":
		return []string{"-vaapi_device", vaapiDevice()}, "format=nv12,hwupload", []string{"-c:v", "h264_vaapi", "-b:v", "4M"}
	case "qsv":
		return []string{"-qsv_device", vaapiDevice()}, "format=nv12", []string{"-c:v", "h264_qsv", "-b:v", "4M"}
	case "nvenc":
		return nil, "format=yuv420p", []string{"-c:v", "h264_nvenc", "-b:v", "4M"}
	default:
		return nil, "format=yuv420p", []string{"-c:v", "libx264", "-threads", "2", "-preset", "veryfast", "-pix_fmt", "yuv420p"}
	}
}

const videoScale = "scale=w='min(iw,1280)':h='min(ih,720)':force_original_aspect_ratio=decrease:force_divisible_by=2"

func toneFilter(hdr string) string {
	transfer := "smpte2084"
	if hdr == "HLG" {
		transfer = "arib-std-b67"
	}
	return "zscale=pin=bt2020:tin=" + transfer + ":min=bt2020nc:t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=tonemap=mobius:desat=2,zscale=t=bt709:m=bt709:r=tv,format=yuv420p"
}
