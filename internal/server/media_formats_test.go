package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestMediaFormats(t *testing.T) {
	for _, group := range []struct {
		formats    map[string]mediaFormat
		extensions string
	}{
		{media.Video, "mp4 webm mkv avi mov m4v wmv flv ts m2ts mpg mpeg rm rmvb vob mts 3gp 3g2 asf ogv f4v divx qt m1v m2v m2t trp tp mpe m2p mk3d ogm wtv dvr-ms mxf dv m3u8 iso bdmv"},
		{media.Audio, "aac flac m4a mp3 ogg opus wav ape wv tta tak aiff aif aifc wma mka oga mpc mp2 ra amr awb spx dsf dff ac3 eac3 dts thd au snd caf mid midi"},
	} {
		for _, ext := range strings.Fields(group.extensions) {
			key := ext
			if transport := transportFormats[ext]; transport != "" {
				key = transport
			}
			format := group.formats[key]
			if format.MIME == "" || format.Demuxer == "" || isAudioFormat(key) == isVideo(key) {
				t.Errorf("invalid format %s: %+v", key, format)
			}
			if !slices.Equal(normalizeLibraryFormats([]string{key}), []string{key}) {
				t.Errorf("library rejected %s", key)
			}
		}
	}
}

func TestMediaMigration18(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
ALTER TABLE audio_tracks DROP COLUMN source;
ALTER TABLE audio_tracks DROP COLUMN cue_start;
ALTER TABLE audio_tracks DROP COLUMN codec;
ALTER TABLE audio_tracks DROP COLUMN seconds;
INSERT INTO libraries(id,public_key,name,directory,kind,formats,sequence) VALUES
 (1,'a','a','/a','music','mp3',1),(2,'b','b','/b','audiobook','m4b',2),(3,'c','c','/c','mixed','mp3,mp4',3);
INSERT INTO readers(id,public_key) VALUES (10,'r');
INSERT INTO audio_tracks(id,library_id,path,stamp,kind,title,artist,album,genre,folder,disc,track,sort_key,search_text,modified,cover,artwork)
 VALUES (20,1,'a.mp3','stamp','music','a','','','','',0,0,'','',0,'','');
INSERT INTO audio_playback(reader_id,track_id,position,duration,updated) VALUES(10,20,11.5,60,0);
PRAGMA user_version=18;`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err = openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	state, err := loadSettings(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Libraries) != 2 || state.Libraries[0].ID != 1 || state.Libraries[1].ID != 3 {
		t.Fatal(state.Libraries)
	}
	for _, lib := range state.Libraries {
		want := audioFormats
		if lib.Kind == "mixed" {
			want = []string{"mp3", "mp4"}
		}
		if !slices.Equal(lib.Formats, want) {
			t.Fatal(lib)
		}
	}
	var codec string
	var seconds, position float64
	err = db.QueryRow("SELECT a.codec,a.seconds,p.position FROM audio_tracks a JOIN audio_playback p ON a.id=p.track_id WHERE p.reader_id=10").Scan(&codec, &seconds, &position)
	if err != nil || codec != "" || seconds != 0 || position != 11.5 {
		t.Fatal(codec, seconds, position, err)
	}
}

func TestAudioFFmpeg(t *testing.T) {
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
	s := aiFixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "song.WV")
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=sample_rate=44100:duration=2", "-metadata", "artist=演奏者", "-metadata", "track=4/9", "-c:a", "wavpack", path)
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("WavPack fixture unavailable: %v %s", err, data)
	}
	if _, err := s.db.Exec("UPDATE libraries SET kind='music',directory=?,formats='mp3'", dir); err != nil {
		t.Fatal(err)
	}
	var err error
	s.state, err = loadSettings(s.db)
	if err != nil {
		t.Fatal(err)
	}
	scan := func() audioItem {
		t.Helper()
		if err := s.scanScope(1, &scanStats{logger: slog.Default()}, nil); err != nil {
			t.Fatal(err)
		}
		body := aiRequest(t, s, "admin", "GET", "audio?view=tracks&kind=music&format=wv", nil, 200)
		var result struct{ Items []audioItem }
		if json.Unmarshal([]byte(body), &result) != nil || len(result.Items) != 1 {
			t.Fatal(body)
		}
		return result.Items[0]
	}
	originalPath := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	initial := scan()
	if initial.Codec != "" || initial.Title != "song" {
		t.Fatal(initial)
	}
	t.Setenv("PATH", originalPath)
	item := scan()
	if item.ID != initial.ID || item.Codec != "wavpack" || item.Seconds != 2 || item.Artist != "演奏者" || item.Track != 4 {
		t.Fatal(item)
	}
	t.Setenv("PATH", t.TempDir())
	if scan() != item {
		t.Fatal("unchanged metadata was not reused")
	}
	t.Setenv("PATH", originalPath)
	if err := os.WriteFile(path+".json", []byte(`{"Title":"标题"}`), 0600); err != nil {
		t.Fatal(err)
	}
	item.Title = "标题"
	if got := scan(); got != item {
		t.Fatal(got)
	}
	url := "audio/file?id=" + strconv.FormatInt(item.ID, 10)
	get := func(query string, status int) string {
		t.Helper()
		return aiRequest(t, s, "admin", "GET", url+query, nil, status)
	}
	if info := get("&info=1", 200); !strings.Contains(info, "wavpack") {
		t.Fatal(info)
	}
	// Saturating video encoding must not block audio playback.
	videoTranscodes <- struct{}{}
	defer func() { <-videoTranscodes }()
	flac := get("&compat=flac&start=0.5", 200)
	if !strings.HasPrefix(flac, "fLaC") {
		t.Fatal("missing FLAC header")
	}
	decode := exec.Command("ffmpeg", "-v", "error", "-i", "pipe:0", "-f", "s16le", "pipe:1")
	decode.Stdin = strings.NewReader(flac)
	pcm, err := decode.Output()
	if err != nil {
		t.Fatal(err)
	}
	original, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-f", "s16le", "pipe:1").Output()
	if err != nil || len(original) != 44100*2*2 || !bytes.Equal(pcm, original[44100:]) {
		t.Fatalf("FLAC seek or PCM mismatch: %v, %d bytes", err, len(pcm))
	}
	if encoders, _ := exec.Command("ffmpeg", "-v", "error", "-encoders").Output(); bytes.Contains(encoders, []byte("libmp3lame")) {
		if mp3 := get("&compat=mp3&start=1", 200); len(mp3) < 20000 || !strings.HasPrefix(mp3, "ID3") {
			t.Fatal("invalid MP3 stream")
		}
	}
	for range cap(audioTranscodes) {
		audioTranscodes <- struct{}{}
		defer func() { <-audioTranscodes }()
	}
	get("&compat=flac&start=0", 429)
	raw, err := os.ReadFile(path)
	if err != nil || get("&download&compat=mp3&start=0", 200) != string(raw) {
		t.Fatal("download changed")
	}
}
