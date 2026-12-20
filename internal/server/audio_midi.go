package server

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"os"
	"os/exec"
	"time"
)

func isMIDI(format string) bool { return format == "mid" || format == "midi" }

func soundFont() string {
	if path := os.Getenv("WACKY_SOUNDFONT"); path != "" {
		return path
	}
	for _, path := range []string{"/usr/share/soundfonts/TimGM6mb.sf2", "/usr/share/sounds/sf2/default-GM.sf2", "/usr/share/sounds/sf2/TimGM6mb.sf2"} {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

var synthSlots = make(chan struct{}, 2)

// Render to a private temporary WAV so the browser can seek and use Range.
func serveMIDI(w http.ResponseWriter, r *http.Request, f *os.File) {
	var marker [4]byte
	st, err := f.Stat()
	if err != nil || st.Size() > 8<<20 {
		fail(w, 422, "MIDI 文件过大")
		return
	}
	if _, err = f.ReadAt(marker[:], 0); err != nil || string(marker[:]) != "MThd" {
		fail(w, 422, "无法识别 MIDI")
		return
	}
	font := soundFont()
	bin, err := exec.LookPath("fluidsynth")
	if font == "" || err != nil {
		fail(w, 503, "需要 FluidSynth 和 SoundFont 音色库")
		return
	}
	select {
	case synthSlots <- struct{}{}:
		defer func() { <-synthSlots }()
	default:
		fail(w, 429, "MIDI 合成繁忙")
		return
	}
	wav, err := os.CreateTemp("", "wacky-midi-*.wav")
	if err != nil {
		fail(w, 503, "无法创建 MIDI 临时文件")
		return
	}
	defer wav.Close()
	if err := os.Remove(wav.Name()); err != nil {
		defer os.Remove(wav.Name())
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-niq", "-R", "0", "-C", "0", "-F", "/dev/stdout", "-T", "raw", "-O", "s16", "-r", "44100", font, "/proc/self/fd/0")
	cmd.Env = append(os.Environ(), "OMP_NUM_THREADS=1")
	cmd.Stdin = f
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		fail(w, 503, "无法启动 MIDI 合成")
		return
	}
	const maxPCM = 256 << 20
	_, err = wav.Seek(44, io.SeekStart)
	n, copyErr := io.Copy(wav, io.LimitReader(out, maxPCM+1))
	if copyErr != nil || n > maxPCM {
		cancel()
	}
	if waitErr := cmd.Wait(); err != nil || copyErr != nil || waitErr != nil || n <= 0 || n > maxPCM {
		fail(w, 422, "MIDI 合成失败或曲目过长")
		return
	}
	header := make([]byte, 44)
	copy(header, "RIFF")
	copy(header[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(header[16:], 16)
	binary.LittleEndian.PutUint16(header[20:], 1)
	binary.LittleEndian.PutUint16(header[22:], 2)
	binary.LittleEndian.PutUint32(header[4:], uint32(n+36))
	binary.LittleEndian.PutUint32(header[24:], 44100)
	binary.LittleEndian.PutUint32(header[28:], 44100*4)
	binary.LittleEndian.PutUint16(header[32:], 4)
	binary.LittleEndian.PutUint16(header[34:], 16)
	copy(header[36:], "data")
	binary.LittleEndian.PutUint32(header[40:], uint32(n))
	if _, err = wav.WriteAt(header[:44], 0); err != nil {
		fail(w, 503, "无法写入合成音频")
		return
	}
	if r.URL.Query().Has("info") {
		reply(w, map[string]any{"Codec": "midi", "Seconds": float64(n) / (44100 * 4)})
		return
	}
	if r.URL.Query().Has("compat") {
		serveCompatibleAudio(w, r, wav, "wav", 0, 0)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	if _, ok := w.(*artifactWriter); ok {
		_, _ = wav.Seek(0, io.SeekStart)
		_, _ = io.Copy(w, wav)
		return
	}
	http.ServeContent(w, r, "track.wav", st.ModTime(), wav)
}
