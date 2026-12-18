package server

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const audioCollectionSchema = `
CREATE TABLE IF NOT EXISTS audio_favorites (
 list_id INTEGER NOT NULL REFERENCES lists(id) ON DELETE CASCADE,
 track_id INTEGER NOT NULL REFERENCES audio_tracks(id) ON DELETE CASCADE,
 added_ms INTEGER NOT NULL, PRIMARY KEY(list_id,track_id));
CREATE INDEX IF NOT EXISTS favorites_track ON audio_favorites(track_id,list_id);
CREATE TABLE IF NOT EXISTS audio_tags (
 tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
 track_id INTEGER NOT NULL REFERENCES audio_tracks(id) ON DELETE CASCADE,
 PRIMARY KEY(tag_id,track_id));
CREATE INDEX IF NOT EXISTS tags_track ON audio_tags(track_id,tag_id);
`

func (s *Server) checkCollectionTarget(w http.ResponseWriter, r *http.Request, session Session, book, track int64, bookStatus int) bool {
	if track == 0 {
		if _, ok := s.accessibleBook(session, book); ok {
			return true
		}
		fail(w, bookStatus, "书籍不存在")
		return false
	}
	if book != 0 {
		fail(w, 400, "只能选择一个收藏或标签对象")
		return false
	}
	var ok bool
	err := s.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM audio_tracks a WHERE a.id=? AND "+audioAccess+")", track, session.Admin, session.readerID).Scan(&ok)
	if err != nil {
		storageError(w, err)
		return false
	}
	if !ok {
		fail(w, 404, "音频不存在")
	}
	return ok
}

// The player can remain open on any page. Resolve the visible track IDs in one batch.
func (s *Server) audioCollections(w http.ResponseWriter, r *http.Request, session Session) {
	ids := strings.Split(r.URL.Query().Get("ids"), ",")
	if len(ids) > 200 {
		fail(w, 400, "音频数量过多")
		return
	}
	args := []any{session.Admin, session.readerID}
	for _, raw := range ids {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			fail(w, 400, "音频编号无效")
			return
		}
		args = append(args, id)
	}
	args = append(args, session.readerID)
	lists := map[string][]int64{}
	tags := []tag{}
	query := `WITH visible AS (SELECT a.id FROM audio_tracks a WHERE ` + audioAccess + ` AND a.id IN (?` + strings.Repeat(",?", len(ids)-1) + `)),
 owner AS (SELECT id,initialized FROM readers WHERE public_key=?)
 SELECT 0,l.name,f.track_id FROM lists l LEFT JOIN audio_favorites f ON f.list_id=l.id AND f.track_id IN visible WHERE l.reader_id=(SELECT id FROM owner)
 UNION ALL SELECT 0,'我的收藏',NULL WHERE NOT EXISTS(SELECT 1 FROM owner WHERE initialized=1)
 UNION ALL SELECT t.id,t.name,x.track_id FROM tags t LEFT JOIN audio_tags x ON x.tag_id=t.id AND x.track_id IN visible WHERE t.reader_id=(SELECT id FROM owner)
 ORDER BY 2,1,3`
	err := readRowsContext(r.Context(), s.db, query, func(rows *sql.Rows) error {
		var id int64
		var name string
		var track sql.NullInt64
		if err := rows.Scan(&id, &name, &track); err != nil {
			return err
		}
		if id == 0 {
			if lists[name] == nil {
				lists[name] = []int64{}
			}
			if track.Valid {
				lists[name] = append(lists[name], track.Int64)
			}
		} else {
			if len(tags) == 0 || tags[len(tags)-1].ID != id {
				tags = append(tags, tag{ID: id, Name: name, Books: []int64{}})
			}
			if track.Valid {
				t := &tags[len(tags)-1]
				t.Books = append(t.Books, track.Int64)
			}
		}
		return nil
	}, args...)
	if err != nil {
		if r.Context().Err() == nil {
			storageError(w, err)
		}
		return
	}
	reply(w, map[string]any{"lists": lists, "tags": tags})
}

type savedTrack struct {
	ID, Library                        int64
	Title, Kind, Album, Artist, Format string
	Cover                              bool
	Added                              *time.Time `json:",omitempty"`
}

const savedFavorites = ` FROM lists l JOIN audio_favorites x ON x.list_id=l.id JOIN audio_tracks a ON a.id=x.track_id WHERE l.reader_id=(SELECT id FROM readers WHERE public_key=?) AND ` + audioAccess
const savedTags = ` FROM audio_tags x JOIN audio_tracks a ON a.id=x.track_id WHERE x.tag_id=? AND ` + audioAccess

func (s *Server) favoriteTrackCounts(ctx context.Context, session Session) (map[string]int, error) {
	counts := map[string]int{}
	err := readRowsContext(ctx, s.db, "SELECT l.name,count(*)"+savedFavorites+" GROUP BY l.id", func(rows *sql.Rows) error {
		var name string
		var count int
		if err := rows.Scan(&name, &count); err != nil {
			return err
		}
		counts[name] = count
		return nil
	}, session.readerID, session.Admin, session.readerID)
	return counts, err
}

// Keep the existing work order, then fill the remaining page slots with audio.
func (s *Server) personalPage(ctx context.Context, session Session, ids []int64, requested, list string, tagID int64, tracks int) (personalPage, error) {
	from := "x.added_ms" + savedFavorites + " AND l.name=?"
	args := []any{session.readerID, session.Admin, session.readerID, list}
	if tagID != 0 {
		from = "NULL" + savedTags
		args = []any{tagID, session.Admin, session.readerID}
		if err := s.db.QueryRowContext(ctx, "SELECT count(*)"+savedTags, args...).Scan(&tracks); err != nil {
			return personalPage{}, err
		}
	}
	return s.pageWithTracks(ctx, s.sortedWorks(slices.Clone(ids)), requested, tracks, from, "a.title,a.id", args)
}

func (s *Server) pageWithTracks(ctx context.Context, works []int64, requested string, tracks int, from, order string, args []any) (personalPage, error) {
	p, offset := s.pageWorks(works, requested, tracks)
	limit := s.state.pageSize() - len(p.IDs)
	if limit == 0 || tracks <= offset {
		return p, nil
	}
	query := "SELECT a.id,a.library_id,a.title,a.kind,a.album,a.artist,a.path,a.artwork<>''," + from + " ORDER BY " + order + " LIMIT ? OFFSET ?"
	err := readRowsContext(ctx, s.db, query, func(rows *sql.Rows) error {
		var item savedTrack
		var path string
		var added sql.NullInt64
		if err := rows.Scan(&item.ID, &item.Library, &item.Title, &item.Kind, &item.Album, &item.Artist, &path, &item.Cover, &added); err != nil {
			return err
		}
		item.Format = fileFormat(path)
		if added.Valid {
			date := fromMillis(added.Int64)
			item.Added = &date
		}
		p.Tracks = append(p.Tracks, item)
		return nil
	}, append(args, limit, offset)...)
	return p, err
}
