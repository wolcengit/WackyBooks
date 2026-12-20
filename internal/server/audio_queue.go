package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

const audioSnapshotMaxTracks = 10000
const audioItemQuery = `SELECT a.id,a.library_id,a.title,a.artist,a.album,a.genre,a.folder,a.path,a.disc,a.track,a.artwork<>'',coalesce(p.position,0),coalesce(p.duration,0),a.codec,a.seconds,a.source<>''`

func scanAudioItem(rows *sql.Rows) (audioItem, error) {
	t := audioItem{Kind: "music"}
	var path string
	err := rows.Scan(&t.ID, &t.Library, &t.Title, &t.Artist, &t.Album, &t.Genre, &t.Folder, &path, &t.Disc, &t.Track, &t.Cover, &t.Position, &t.Duration, &t.Codec, &t.Seconds, &t.Cue)
	t.Format = fileFormat(path)
	return t, err
}

// Read an ordered window once. Track metadata and permission checks are live,
// but neither a new scan nor a metadata change can reorder these IDs.
func (s *Server) audioSnapshot(w http.ResponseWriter, r *http.Request, fromWhere string, args []any, offset int) {
	start := 0
	if offset >= audioSnapshotMaxTracks {
		start = offset - audioSnapshotMaxTracks/2
	}
	ids := make([]int64, 0)
	err := readRowsContext(r.Context(), s.db, "SELECT a.id"+fromWhere+" ORDER BY "+audioTrackOrder+" LIMIT ? OFFSET ?", func(row *sql.Rows) error {
		var id int64
		if err := row.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
		return nil
	}, append(args, audioSnapshotMaxTracks+1, start)...)
	if err != nil {
		if r.Context().Err() == nil {
			storageError(w, err)
		}
		return
	}
	truncated := len(ids) > audioSnapshotMaxTracks || start > 0
	if len(ids) > audioSnapshotMaxTracks {
		ids = ids[:audioSnapshotMaxTracks]
	}
	index := offset - start
	if locate := r.URL.Query().Get("locate"); locate != "" {
		id, _ := strconv.ParseInt(locate, 10, 64)
		index = slices.Index(ids, id)
	}
	if index < 0 || index >= len(ids) {
		fail(w, 404, "曲目已变化，请刷新")
		return
	}
	reply(w, map[string]any{"ids": ids, "index": index, "truncated": truncated})
}

// Keep unavailable slots without returning their old metadata. This lets the
// player skip deleted tracks without accidentally jumping to a new neighbour.
func (s *Server) audioSlots(w http.ResponseWriter, r *http.Request, session Session) {
	key := r.URL.Query().Get("ids")
	if len(key) > 4200 {
		fail(w, 400, "队列片段过长")
		return
	}
	parts := strings.Split(key, ",")
	if len(parts) > 200 {
		fail(w, 400, "队列片段过长")
		return
	}
	ids := make([]int64, 0, len(parts))
	for _, part := range parts {
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			fail(w, 400, "队列曲目无效")
			return
		}
		ids = append(ids, id)
	}
	raw, _ := json.Marshal(ids)
	found := make(map[int64]audioItem, len(ids))
	query := audioItemQuery + ` FROM audio_tracks a LEFT JOIN audio_playback p ON p.track_id=a.id
      AND p.reader_id=(SELECT id FROM readers WHERE public_key=?) WHERE ` + audioAccess + ` AND a.id IN (SELECT value FROM json_each(?))`
	err := readRowsContext(r.Context(), s.db, query, func(rows *sql.Rows) error {
		item, err := scanAudioItem(rows)
		if err == nil {
			found[item.ID] = item
		}
		return err
	}, session.readerID, session.Admin, session.readerID, string(raw))
	if err != nil {
		if r.Context().Err() == nil {
			storageError(w, err)
		}
		return
	}
	items := make([]*audioItem, len(ids))
	for i, id := range ids {
		if item, ok := found[id]; ok {
			items[i] = &item
		}
	}
	reply(w, map[string]any{"items": items})
}
