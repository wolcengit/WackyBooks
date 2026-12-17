package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	audiotag "github.com/dhowden/tag"
)

const audioSchema = `
CREATE TABLE IF NOT EXISTS audio_tracks (
 id INTEGER PRIMARY KEY AUTOINCREMENT, library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
 path TEXT NOT NULL, stamp TEXT NOT NULL, kind TEXT NOT NULL, title TEXT NOT NULL, artist TEXT NOT NULL,
 album TEXT NOT NULL, genre TEXT NOT NULL, folder TEXT NOT NULL, disc INTEGER NOT NULL, track INTEGER NOT NULL,
 sort_key TEXT NOT NULL, search_text TEXT NOT NULL, modified INTEGER NOT NULL, cover TEXT NOT NULL, artwork TEXT NOT NULL,
 codec TEXT NOT NULL DEFAULT '', seconds REAL NOT NULL DEFAULT 0,
 source TEXT NOT NULL DEFAULT '', cue_start REAL NOT NULL DEFAULT 0,
 active INTEGER NOT NULL DEFAULT 1, UNIQUE(library_id,path));
CREATE INDEX IF NOT EXISTS audio_order ON audio_tracks(kind,library_id,album,disc,track,sort_key,id) WHERE active=1;
CREATE INDEX IF NOT EXISTS audio_new ON audio_tracks(kind,modified DESC,id) WHERE active=1;
CREATE INDEX IF NOT EXISTS audio_artist ON audio_tracks(kind,artist) WHERE active=1;
CREATE INDEX IF NOT EXISTS audio_genre ON audio_tracks(kind,genre) WHERE active=1;
CREATE INDEX IF NOT EXISTS audio_folder ON audio_tracks(kind,folder) WHERE active=1;
CREATE TABLE IF NOT EXISTS audio_playback (
 reader_id INTEGER NOT NULL REFERENCES readers(id), track_id INTEGER NOT NULL REFERENCES audio_tracks(id) ON DELETE CASCADE,
 position REAL NOT NULL, duration REAL NOT NULL, updated INTEGER NOT NULL, PRIMARY KEY(reader_id,track_id));
CREATE INDEX IF NOT EXISTS audio_recent ON audio_playback(reader_id,updated DESC);
CREATE TABLE IF NOT EXISTS audio_covers (hash TEXT PRIMARY KEY, jpeg BLOB NOT NULL);
`

type audioTags struct {
	Title, Artist, Album, Genre string
	Disc, Track                 int
}

type audioEntry struct {
	source   string
	cueStart float64
	audioTags
	codec                               string
	seconds                             float64
	path, stamp, folder, cover, artwork string
	modified                            int64
}

type audioScan struct {
	cues      map[string][]cueTrack
	sources   map[string]string
	root      *os.Root
	remaining map[string]string
	changed   []audioEntry
	count     int
	dir       string
	names     map[string]bool
}

func (s *Server) startAudioScan(ctx context.Context, lib Library, root *os.Root) (*audioScan, error) {
	a := &audioScan{root: root, remaining: map[string]string{}, cues: map[string][]cueTrack{}, sources: map[string]string{}}
	err := readRowsContext(ctx, s.db, `SELECT path,stamp,source FROM audio_tracks WHERE library_id=? AND active=1`, func(rows *sql.Rows) error {
		var path, stamp, source string
		if err := rows.Scan(&path, &stamp, &source); err != nil {
			return err
		}
		a.remaining[path] = stamp
		if source != "" {
			a.sources[path] = source
		}
		return nil
	}, lib.ID)
	if err != nil {
		return nil, err
	}
	return a, nil
}

// Allow seeks over large media payloads, but cap cumulative metadata reads.
type tagReader struct {
	io.ReadSeeker
	remaining  int64
	operations int
}

func (r *tagReader) Read(p []byte) (int, error) {
	r.operations--
	if r.remaining <= 0 || r.operations < 0 {
		return 0, io.EOF
	}
	n, err := r.ReadSeeker.Read(p[:min(int64(len(p)), r.remaining)])
	r.remaining -= int64(n)
	return n, err
}

func embeddedAudio(root *os.Root, name string) (tags audioTags, picture []byte) {
	f, err := root.Open(name)
	if err != nil {
		return
	}
	defer f.Close()
	// A malformed tag must not take down the background scan.
	defer func() {
		if recover() != nil {
			tags = audioTags{}
			picture = nil
		}
	}()
	m, err := audiotag.ReadFrom(&tagReader{f, 12 << 20, 50000})
	if err != nil {
		return
	}
	tags.Title = audioText(m.Title())
	tags.Artist = audioText(m.Artist())
	tags.Album = audioText(m.Album())
	tags.Genre = audioText(m.Genre())
	tags.Disc, _ = m.Disc()
	tags.Track, _ = m.Track()
	if p := m.Picture(); p != nil && len(p.Data) <= 8<<20 {
		picture = p.Data
	}
	return
}

func audioText(s string) string {
	if len(s) > 2048 {
		return ""
	}
	if utf8.ValidString(s) {
		// Some ID3 writers store Chinese bytes in frames marked ISO-8859-1.
		var raw []byte
		high := 0
		for _, r := range s {
			if r > 255 {
				high = 0
				break
			}
			if r >= 128 {
				high++
			}
			raw = append(raw, byte(r))
		}
		if high >= 3 {
			name, skip := detectTXT(raw, "", false)
			out, _ := txtEncodings[name].NewDecoder().Bytes(raw[skip:])
			candidate := string(out)
			if !strings.ContainsRune(candidate, utf8.RuneError) && strings.ContainsFunc(candidate, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
				s = candidate
			}
		}
	} else {
		data := []byte(s)
		name, skip := detectTXT(data, "", false)
		out, _ := txtEncodings[name].NewDecoder().Bytes(data[skip:])
		s = string(out)
	}
	return strings.TrimSpace(strings.ReplaceAll(s, "\x00", " "))
}

var audioDigits = regexp.MustCompile(`[0-9]+`)
var chineseOrdinal = regexp.MustCompile(`第([一二三四五六七八九十百千零〇两]+)(碟|盘|首|曲|集|卷)`)

func normalizeOrdinal(s string) string {
	return chineseOrdinal.ReplaceAllStringFunc(s, func(part string) string {
		n, d := 0, 0
		chars := []rune(part)
		for _, r := range chars[1 : len(chars)-1] {
			switch r {
			case '十', '百', '千':
				n += max(1, d) * map[rune]int{'十': 10, '百': 100, '千': 1000}[r]
				d = 0
			case '两':
				d = 2
			case '〇':
				d *= 10
			default:
				d = d*10 + map[rune]int{'一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}[r]
			}
		}
		return "第" + strconv.Itoa(n+d) + string(chars[len(chars)-1])
	})
}

var audioVolume = regexp.MustCompile(`(?i)^(cd|disc|disk|vol\.?|第) *[0-9一二三四五六七八九十百]+(碟|盘|集|卷)?$`)

func audioSortKey(path string) string {
	return audioDigits.ReplaceAllStringFunc(normalizeOrdinal(strings.ToLower(path)), func(n string) string {
		n = strings.TrimLeft(n, "0")
		return fmt.Sprintf("%04d:%s", len(n), n)
	})
}

func (a *audioScan) add(ctx context.Context, lib Library, rel string, info os.FileInfo, sidecars map[string]bool) {
	a.count++
	dir := filepath.Dir(rel)
	base := strings.TrimSuffix(rel, filepath.Ext(rel))
	// One directory listing avoids probing every cover extension for every track on a NAS.
	if a.dir != dir {
		a.dir = dir
		a.names = nil
		if f, err := a.root.Open(dir); err == nil {
			if names, err := f.Readdirnames(-1); err == nil {
				a.names = map[string]bool{}
				for _, name := range names {
					a.names[name] = true
				}
			}
			f.Close()
		}
	}
	e := audioEntry{path: filepath.ToSlash(rel), folder: filepath.ToSlash(dir), modified: info.ModTime().UnixMilli()}
	e.stamp = fmt.Sprintf("music:%d:%d", info.Size(), info.ModTime().UnixNano())
	auxiliary := func(name string) bool {
		if a.names != nil && !a.names[filepath.Base(name)] {
			return false
		}
		st, err := a.root.Stat(name)
		if err != nil || !st.Mode().IsRegular() {
			return false
		}
		stamp := fmt.Sprintf("|%s:%d:%d", name, st.Size(), st.ModTime().UnixNano())
		e.stamp += stamp
		if imageFormats[fileFormat(name)] {
			e.artwork = bookKey(lib.key, stamp)
		}
		sidecars[bookKey(lib.key, name)] = true
		return true
	}
	meta := rel + ".json"
	if !auxiliary(meta) {
		meta = base + ".json"
		if !auxiliary(meta) {
			meta = ""
		}
	}
	for _, prefix := range []string{base, filepath.Join(dir, "cover"), filepath.Join(dir, "folder")} {
		for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
			if auxiliary(prefix + ext) {
				e.cover = prefix + ext
				break
			}
		}
		if e.cover != "" {
			break
		}
	}
	tracks := a.cues[rel]
	if len(tracks) > 0 {
		auxiliary(tracks[0].sheet)
		same := true
		for _, t := range tracks {
			if a.remaining[cueKey(e.path, t.Track)] != e.stamp {
				same = false
				break
			}
		}
		if same {
			for _, t := range tracks {
				delete(a.remaining, cueKey(e.path, t.Track))
			}
			a.count += len(tracks) - 1
			return
		}
	}
	old := a.remaining[e.path]
	delete(a.remaining, e.path)
	if old == e.stamp && len(tracks) == 0 {
		return
	}
	var tags audioTags
	var picture []byte
	format := fileFormat(rel)
	if isMIDI(format) {
		e.codec = "midi"
	} else if media.Audio[format].NativeTags && len(tracks) == 0 {
		tags, picture = embeddedAudio(a.root, rel)
	} else {
		var probe audioProbe
		if f, err := a.root.Open(rel); err == nil {
			probe = probeAudio(ctx, f, format)
			f.Close()
		}
		// Retry on rescan if ffprobe was missing or the file could not be read.
		if probe.Codec == "" {
			e.stamp += "|unprobed"
			if old == e.stamp && len(tracks) == 0 {
				return
			}
		}
		tags = probe.audioTags
		e.codec, e.seconds = probe.Codec, probe.Seconds
		if e.cover == "" && probe.Picture {
			e.artwork = bookKey(lib.key, e.path+"|"+e.stamp)
		}
	}
	e.audioTags = tags
	if e.cover == "" && len(picture) > 0 && detectImage(picture) != "" {
		e.artwork = fmt.Sprintf("%x", sha256.Sum256(picture))
	}
	if meta != "" {
		if f, err := a.root.Open(meta); err == nil {
			override := tags
			if json.NewDecoder(io.LimitReader(f, 65536)).Decode(&override) == nil {
				e.audioTags = override
			}
			f.Close()
		}
	}
	if e.Title == "" {
		e.Title = filepath.Base(base)
	}
	albumDir := dir
	volume := normalizeOrdinal(filepath.Base(dir))
	if audioVolume.MatchString(volume) && filepath.Dir(dir) != "." {
		albumDir = filepath.Dir(dir)
		if e.Disc == 0 {
			e.Disc, _ = strconv.Atoi(audioDigits.FindString(volume))
		}
	}
	if e.Album == "" {
		e.Album = filepath.Base(albumDir)
		if albumDir == "." {
			e.Album = "未知专辑"
		}
	}
	if e.Artist == "" {
		e.Artist = filepath.Base(filepath.Dir(albumDir))
		if e.Artist == "." {
			e.Artist = "未知艺术家"
		}
	}
	if e.Genre == "" {
		e.Genre = "未分类"
	}
	if len(tracks) > 0 && tracks[len(tracks)-1].start < e.seconds {
		a.splitCue(e, tracks)
		if old != "" {
			a.remaining[e.path] = old
		}
		return
	}
	a.changed = append(a.changed, e)
}

const audioColumns = "library_id,path,stamp,kind,title,artist,album,genre,folder,disc,track,sort_key,search_text,modified,cover,artwork,codec,seconds,source,cue_start"

func (a *audioScan) stage(ctx context.Context, tx *sql.Tx, id int64) error {
	if _, err := tx.ExecContext(ctx, "CREATE TEMP TABLE scan_audio("+audioColumns+")"); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO scan_audio VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, e := range a.changed {
		terms := strings.ToLower(strings.Join([]string{e.Title, e.Album, e.Artist, e.Genre, e.path}, "\n"))
		if _, err := stmt.ExecContext(ctx, id, e.path, e.stamp, "music", e.Title, e.Artist, e.Album, e.Genre, e.folder, e.Disc, e.Track, audioSortKey(e.path), terms, e.modified, e.cover, e.artwork, e.codec, e.seconds, e.source, e.cueStart); err != nil {
			return err
		}
	}
	return nil
}

func (a *audioScan) commit(ctx context.Context, tx *sql.Tx, id int64) error {
	if len(a.remaining) > 0 {
		paths, err := json.Marshal(a.remaining)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE audio_tracks SET active=0 WHERE library_id=? AND path IN (SELECT key FROM json_each(?))`, id, string(paths)); err != nil {
			return err
		}
	}
	if len(a.changed) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO audio_tracks(`+audioColumns+`)
 SELECT * FROM temp.scan_audio WHERE true ON CONFLICT(library_id,path) DO UPDATE SET stamp=excluded.stamp,kind=excluded.kind,title=excluded.title,
 artist=excluded.artist,album=excluded.album,genre=excluded.genre,folder=excluded.folder,disc=excluded.disc,track=excluded.track,
 sort_key=excluded.sort_key,search_text=excluded.search_text,modified=excluded.modified,cover=excluded.cover,artwork=excluded.artwork,codec=excluded.codec,seconds=excluded.seconds,source=excluded.source,cue_start=excluded.cue_start,active=1`)
	return err
}
