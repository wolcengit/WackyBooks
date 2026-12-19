package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Offline stars target only the default list. Tag changes are deltas so a
// delayed upload cannot replace unrelated edits made on another device.
func (s *Server) offlineItem(w http.ResponseWriter, r *http.Request, session Session) {
	q := r.URL.Query()
	kind := q.Get("kind")
	id, _ := strconv.ParseInt(q.Get("id"), 10, 64)
	version, ok := s.progressTarget(session, kind, id)
	if !ok {
		fail(w, 404, "资源不可用")
		return
	}
	fav, tags, col := "favorites", "book_tags", "book_id"
	if kind == "track" {
		fav, tags, col = "audio_favorites", "audio_tags", "track_id"
	}
	if r.Method == "POST" {
		var in struct {
			ReaderKey, ContentVersion string
			Favorite                  *bool
			Add, Remove               []string
		}
		if !decode(w, r, &in) {
			return
		}
		if in.ReaderKey != progressKey(session) || len(in.Add)+len(in.Remove) > 200 {
			fail(w, 400, "收藏或标签无效")
			return
		}
		if in.ContentVersion != version {
			fail(w, 409, "资源版本已变更")
			return
		}
		for _, name := range append(in.Add, in.Remove...) {
			if name == "" || name != strings.TrimSpace(name) || utf8.RuneCountInString(name) > 60 {
				fail(w, 400, "标签名称无效")
				return
			}
		}
		tx, err := s.db.BeginTx(r.Context(), nil)
		if err != nil {
			storageError(w, err)
			return
		}
		defer tx.Rollback()
		reader, err := ensureReader(tx, session.readerID)
		if err == nil && in.Favorite != nil {
			if *in.Favorite {
				_, err = tx.Exec("UPDATE readers SET initialized=1 WHERE id=?", reader)
				if err == nil {
					_, err = tx.Exec("INSERT OR IGNORE INTO lists(reader_id,name) VALUES(?, '我的收藏')", reader)
				}
				extra, seq := "", ""
				if kind == "book" {
					extra = ",sequence"
					seq = ",(SELECT COALESCE(MAX(sequence)+1,0) FROM favorites WHERE list_id=l.id)"
				}
				if err == nil {
					_, err = tx.Exec("INSERT OR IGNORE INTO "+fav+"(list_id,"+col+",added_ms"+extra+") SELECT l.id,?,?"+seq+" FROM lists l WHERE reader_id=? AND name='我的收藏'", id, time.Now().UnixMilli(), reader)
				}
			} else {
				_, err = tx.Exec("DELETE FROM "+fav+" WHERE "+col+"=? AND list_id=(SELECT id FROM lists WHERE reader_id=? AND name='我的收藏')", id, reader)
			}
		}
		for _, name := range in.Remove {
			if err == nil {
				_, err = tx.Exec("DELETE FROM "+tags+" WHERE "+col+"=? AND tag_id=(SELECT id FROM tags WHERE reader_id=? AND name=?)", id, reader, name)
			}
		}
		for _, name := range in.Add {
			if err == nil {
				_, err = tx.Exec("INSERT OR IGNORE INTO tags(reader_id,name) VALUES(?,?)", reader, name)
			}
			if err == nil {
				_, err = tx.Exec("INSERT OR IGNORE INTO "+tags+"(tag_id,"+col+") SELECT id,? FROM tags WHERE reader_id=? AND name=?", id, reader, name)
			}
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			storageError(w, err)
			return
		}
	}
	var star bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM "+fav+" f JOIN lists l ON l.id=f.list_id JOIN readers r ON r.id=l.reader_id WHERE r.public_key=? AND l.name='我的收藏' AND f."+col+"=?)", session.readerID, id).Scan(&star)
	names := []string{}
	if err == nil {
		err = readRows(s.db, "SELECT t.name FROM tags t JOIN "+tags+" a ON a.tag_id=t.id JOIN readers r ON r.id=t.reader_id WHERE r.public_key=? AND a."+col+"=? ORDER BY t.name", func(rows *sql.Rows) error {
			var name string
			e := rows.Scan(&name)
			names = append(names, name)
			return e
		}, session.readerID, id)
	}
	marks := []json.RawMessage{}
	if err == nil && kind == "book" && r.Method == "GET" {
		marks, err = s.annotationList(session, id)
	}
	if err != nil {
		storageError(w, err)
		return
	}
	out := map[string]any{"ok": true, "favorite": star, "tags": names, "marks": marks, "version": version}
	if r.Method == "GET" {
		progress, err := currentProgress(s.db, session.readerID, kind, id, version)
		if err != nil {
			storageError(w, err)
			return
		}
		out["progress"] = progress
		out["reader"] = progressKey(session)
	}
	reply(w, out)
}
