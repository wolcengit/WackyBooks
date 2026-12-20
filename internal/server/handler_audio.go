package server

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const audioTrackOrder = "a.library_id,a.album,a.disc,a.track,a.sort_key,a.id"
const audioAccess = ` a.active=1 AND a.kind='music' AND (? OR a.library_id IN (SELECT g.library_id FROM grants g JOIN users u ON u.id=g.reader_id JOIN readers r ON r.id=u.id WHERE r.public_key=? AND u.disabled=0))`

type audioItem struct {
	Cue                                         bool
	Kind                                        string
	ID, Library                                 int64
	Title, Artist, Album, Genre, Folder, Format string
	Disc, Track                                 int
	Cover                                       bool
	Position, Duration, Seconds                 float64
	Codec                                       string
}
type audioGroup struct {
	Name           string
	Count          int
	Cover, Library int64
}

func (s *Server) audio(w http.ResponseWriter, r *http.Request, session Session) {
	if r.URL.Path == "/api/audio" {
		s.audioList(w, r, session)
		return
	}
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	var dir, path, cover, hash, source, codec string
	var offset, seconds float64
	err := s.db.QueryRowContext(r.Context(), `SELECT l.directory,a.path,a.cover,a.artwork,a.source,a.cue_start,a.seconds,a.codec FROM audio_tracks a JOIN libraries l ON l.id=a.library_id WHERE a.id=? AND `+audioAccess, id, session.Admin, session.readerID).Scan(&dir, &path, &cover, &hash, &source, &offset, &seconds, &codec)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "音频不存在")
		return
	}
	if err != nil {
		storageError(w, err)
		return
	}
	if source != "" {
		path = source
	}
	if r.URL.Path == "/api/audio/progress" {
		s.audioProgress(w, r, session, id)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Path == "/api/audio/cover" {
		s.audioCover(w, r, dir, path, cover, hash)
		return
	}
	f, err := (Book{root: dir, Path: path}).open()
	if err != nil {
		fail(w, 404, "无法打开音频")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		fail(w, 404, "音频不可用")
		return
	}
	format := fileFormat(path)
	if !isAudioFormat(format) {
		fail(w, 404, "不支持的音频格式")
		return
	}
	q := r.URL.Query()
	if !q.Has("download") {
		if q.Has("info") && source != "" {
			reply(w, map[string]any{"Codec": codec, "Seconds": seconds})
			return
		}
		if offlineRequest(r) && !q.Has("info") && (isMIDI(format) || q.Has("compat") || source != "") {
			serveOfflineAudio(w, r, Book{root: dir, Path: path, Format: format}, offset, seconds, source != "")
			return
		}
		if isMIDI(format) {
			serveMIDI(w, r, f)
			return
		}
		if q.Has("info") {
			probe := probeAudio(r.Context(), f, format)
			reply(w, map[string]any{"Codec": probe.Codec, "Seconds": probe.Seconds})
			return
		}
		if q.Has("compat") || source != "" {
			if source == "" {
				seconds = 0
			}
			serveCompatibleAudio(w, r, f, format, offset, seconds)
			return
		}
	}
	w.Header().Set("Content-Type", media.Audio[format].MIME)
	if r.URL.Query().Has("download") {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(path)}))
	}
	offlineFile(w, r, info.Name(), f, info)
}

func (s *Server) audioProgress(w http.ResponseWriter, r *http.Request, session Session, id int64) {
	var in struct{ Position, Duration float64 }
	if !decode(w, r, &in) {
		return
	}
	if in.Position < 0 || in.Duration <= 0 || in.Position > in.Duration || in.Duration > 31536000 {
		fail(w, 400, "播放进度无效")
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		storageError(w, err)
		return
	}
	defer tx.Rollback()
	reader, err := ensureReader(tx, session.readerID)
	if err == nil {
		_, err = tx.Exec(`INSERT INTO audio_playback(reader_id,track_id,position,duration,updated) VALUES(?,?,?,?,?)
 ON CONFLICT(reader_id,track_id) DO UPDATE SET revision=audio_playback.revision+1,mutation='',position=excluded.position,duration=excluded.duration,updated=excluded.updated`, reader, id, in.Position, in.Duration, time.Now().UnixMilli())
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		storageError(w, err)
		return
	}
	reply(w, true)
}

func (s *Server) audioList(w http.ResponseWriter, r *http.Request, session Session) {
	q := r.URL.Query()
	view := q.Get("view")
	if kind := q.Get("kind"); kind != "music" && !(view == "collections" && kind == "") {
		fail(w, 400, "音频查询无效")
		return
	}
	if view == "collections" {
		s.audioCollections(w, r, session)
		return
	}
	groups := map[string]string{"album": "a.album", "artist": "a.artist", "genre": "a.genre", "folder": "a.folder"}
	if len(q.Get("q")) > 1024 || (groups[view] == "" && view != "tracks" && view != "new" && view != "recent") {
		fail(w, 400, "音频查询无效")
		return
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit < 1 || limit > maxPageSize {
		s.mu.Lock()
		sizes := s.state.displaySettings()
		s.mu.Unlock()
		limit = sizes.Audio
		if view == "recent" || view == "new" {
			limit = sizes.AudioHome
		}
	}
	offset = max(0, offset)
	from := ` FROM audio_tracks a`
	where := ` WHERE ` + audioAccess
	args := []any{session.Admin, session.readerID}
	for _, field := range []string{"library", "album", "artist", "genre", "folder"} {
		if val := q.Get(field); val != "" {
			column := groups[field]
			if field == "library" {
				column = "a.library_id"
			}
			where += " AND " + column + "=?"
			args = append(args, val)
		}
	}
	if format := q.Get("format"); format != "" {
		if !isAudioFormat(format) {
			fail(w, 400, "音频格式无效")
			return
		}
		where += " AND lower(substr(a.path,-?))=?"
		args = append(args, len(format)+1, "."+format)
	}
	if term := strings.TrimSpace(q.Get("q")); term != "" {
		where += " AND instr(a.search_text,?)>0"
		args = append(args, strings.ToLower(term))
	}
	ctx := r.Context()
	items := []audioItem{}
	categories := []audioGroup{}
	total := 0
	var err error
	if column := groups[view]; column != "" {
		lib := "0"
		group := column
		if view == "folder" || view == "album" {
			lib = "a.library_id"
			group += ",a.library_id"
		}
		query := `SELECT ` + column + `,count(*),coalesce(min(CASE WHEN a.artwork<>'' THEN a.id END),0),` + lib + `,count(*) OVER()` + from + where + " GROUP BY " + group + " ORDER BY " + group + " LIMIT ? OFFSET ?"
		err = readRowsContext(ctx, s.db, query, func(rows *sql.Rows) error {
			var g audioGroup
			if err := rows.Scan(&g.Name, &g.Count, &g.Cover, &g.Library, &total); err != nil {
				return err
			}
			categories = append(categories, g)
			return nil
		}, append(args, limit, offset)...)
	} else {
		join := ` LEFT JOIN audio_playback p ON p.track_id=a.id AND p.reader_id=(SELECT id FROM readers WHERE public_key=?)`
		order := audioTrackOrder
		if view == "new" {
			order = "a.modified DESC,a.id"
		}
		if view == "recent" {
			join = strings.Replace(join, "LEFT JOIN", "JOIN", 1)
			where += " AND p.position>0 AND p.position<p.duration"
			order = "p.updated DESC,a.id"
		}
		if view == "tracks" && q.Has("locate") {
			// Locate the track in album order, including tracks beyond the first page.
			err = s.db.QueryRowContext(ctx, "SELECT n FROM (SELECT a.id,row_number() OVER(ORDER BY "+order+")-1 AS n"+from+where+") WHERE id=?", append(args, q.Get("locate"))...).Scan(&offset)
			if errors.Is(err, sql.ErrNoRows) {
				fail(w, 404, "曲目已变化，请刷新")
				return
			}
			if err != nil {
				storageError(w, err)
				return
			}
		}
		countFrom, countArgs := from, args
		if view == "recent" {
			countFrom += join
			countArgs = append([]any{session.readerID}, args...)
		}
		if err := s.db.QueryRowContext(ctx, "SELECT count(*)"+countFrom+where, countArgs...).Scan(&total); err != nil {
			storageError(w, err)
			return
		}
		query := `SELECT a.id,a.library_id,a.title,a.artist,a.album,a.genre,a.folder,a.path,a.disc,a.track,a.artwork<>'',coalesce(p.position,0),coalesce(p.duration,0),a.codec,a.seconds,a.source<>''` + from + join + where + " ORDER BY " + order + " LIMIT ? OFFSET ?"
		args = append([]any{session.readerID}, args...)
		err = readRowsContext(ctx, s.db, query, func(rows *sql.Rows) error {
			t := audioItem{Kind: "music"}
			var path string
			if err := rows.Scan(&t.ID, &t.Library, &t.Title, &t.Artist, &t.Album, &t.Genre, &t.Folder, &path, &t.Disc, &t.Track, &t.Cover, &t.Position, &t.Duration, &t.Codec, &t.Seconds, &t.Cue); err != nil {
				return err
			}
			t.Format = fileFormat(path)
			items = append(items, t)
			return nil
		}, append(args, limit, offset)...)
	}
	if err != nil {
		if ctx.Err() == nil {
			storageError(w, err)
		}
		return
	}
	reply(w, map[string]any{"items": items, "groups": categories, "total": total, "offset": offset, "limit": limit})
}

// Bound parallel decoding even when many album covers enter the viewport together.
var audioDecodes = make(chan struct{}, 2)

func (s *Server) audioCover(w http.ResponseWriter, r *http.Request, dir, path, cover, hash string) {
	if hash == "" {
		fail(w, 404, "无封面")
		return
	}
	var data []byte
	select {
	case audioDecodes <- struct{}{}:
	case <-r.Context().Done():
		return
	}
	err := s.db.QueryRowContext(r.Context(), "SELECT jpeg FROM audio_covers WHERE hash=?", hash).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		data = audioThumbnail(r.Context(), dir, path, cover)
		if len(data) > 0 {
			_, _ = s.db.ExecContext(r.Context(), "INSERT OR IGNORE INTO audio_covers(hash,jpeg) VALUES(?,?)", hash, data)
		}
	}
	<-audioDecodes
	if len(data) == 0 {
		fail(w, 404, "封面不可用")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", strconv.Quote(hash))
	if offlineRequest(r) {
		offlineBytes(w, r, data)
	} else {
		http.ServeContent(w, r, "cover.jpg", time.Time{}, bytes.NewReader(data))
	}
}

func audioThumbnail(ctx context.Context, dir, path, cover string) []byte {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	var raw []byte
	if cover != "" {
		f, err := root.Open(cover)
		if err != nil {
			return nil
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
			return nil
		}
		raw, err = io.ReadAll(io.LimitReader(f, 8<<20))
		if err != nil {
			return nil
		}
	} else {
		if media.Audio[fileFormat(path)].NativeTags {
			_, raw = embeddedAudio(root, path)
		} else if f, err := root.Open(path); err == nil {
			defer f.Close()
			args := append([]string{"-nostdin", "-v", "error"}, audioInput(f, fileFormat(path))...)
			args = append(args, "-i", "/proc/self/fd/0", "-map", "0:v:0", "-frames:v", "1", "-c:v", "copy", "-f", "image2pipe", "pipe:1")
			raw, _ = mediaOutput(ctx, 8*time.Second, 8<<20, f, "ffmpeg", args...)
		}
	}
	if !fitsImage(bytes.NewReader(raw), detectImage(raw), 12000000) {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	width, height := src.Bounds().Dx(), src.Bounds().Dy()
	scale := max(width, height, 320)
	thumb := image.NewRGBA(image.Rect(0, 0, max(1, width*320/scale), max(1, height*320/scale)))
	draw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), src, src.Bounds(), draw.Src, nil)
	var buf bytes.Buffer
	if jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: 85}) != nil {
		return nil
	}
	return buf.Bytes()
}
