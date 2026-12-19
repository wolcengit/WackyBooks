package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// These optional tables can be added to an existing v23 installation without
// changing the format understood by older servers.
const readerExtrasSchema = `
CREATE TABLE IF NOT EXISTS progress_history(reader_id INTEGER NOT NULL REFERENCES readers(id) ON DELETE CASCADE, kind TEXT NOT NULL, resource_id INTEGER NOT NULL, revision INTEGER NOT NULL, payload TEXT NOT NULL, PRIMARY KEY(reader_id,kind,resource_id,revision));
CREATE TABLE IF NOT EXISTS progress_devices(reader_id INTEGER NOT NULL REFERENCES readers(id) ON DELETE CASCADE, kind TEXT NOT NULL,resource_id INTEGER NOT NULL,mutation TEXT NOT NULL,device TEXT NOT NULL,PRIMARY KEY(reader_id,kind,resource_id));
CREATE TRIGGER IF NOT EXISTS delete_book_progress AFTER DELETE ON books BEGIN
 DELETE FROM progress_history WHERE kind='book' AND resource_id=OLD.id;
 DELETE FROM progress_devices WHERE kind='book' AND resource_id=OLD.id;
END;
CREATE TRIGGER IF NOT EXISTS delete_track_progress AFTER DELETE ON audio_tracks BEGIN
 DELETE FROM progress_history WHERE kind='track' AND resource_id=OLD.id;
 DELETE FROM progress_devices WHERE kind='track' AND resource_id=OLD.id;
END;
CREATE TABLE IF NOT EXISTS annotations(reader_id INTEGER NOT NULL REFERENCES readers(id) ON DELETE CASCADE,book_id INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,uid TEXT NOT NULL,content_version TEXT NOT NULL,payload TEXT NOT NULL,updated INTEGER NOT NULL,PRIMARY KEY(reader_id,book_id,uid));
CREATE TABLE IF NOT EXISTS offline_time(reader_id INTEGER NOT NULL REFERENCES readers(id) ON DELETE CASCADE,book_id INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,visit TEXT NOT NULL,elapsed INTEGER NOT NULL,received INTEGER NOT NULL,PRIMARY KEY(reader_id,book_id,visit));
`

type annotation struct {
	Offset     int64
	Revision   int64
	MutationID string `json:",omitempty"`
	ReaderKey  string `json:",omitempty"`

	UID, Note, Quote, Color, ContentVersion string
	Position                                int64
	Locator                                 *location
	Delete                                  bool
}

func (s *Server) annotations(w http.ResponseWriter, r *http.Request, session Session) {
	if r.Method == "GET" && r.URL.Query().Get("all") == "1" {
		s.annotationLibrary(w, r, session)
		return
	}
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	version, ok := s.progressTarget(session, "book", id)
	if !ok {
		fail(w, 404, "图书不可用")
		return
	}
	if r.Method == "POST" {
		var a annotation
		if !decode(w, r, &a) {
			return
		}
		if a.Offset < 0 || a.Offset > 1<<40 || (a.ReaderKey != "" && a.ReaderKey != progressKey(session)) || len(a.MutationID) > 80 || len(a.UID) < 8 || len(a.UID) > 80 || len(a.Note) > 12000 || len(a.Quote) > 6000 || len(a.Color) > 20 || a.Position < 0 || a.Position > 1<<40 || (a.Locator != nil && (len(a.Locator.CFI) > 2048 || len(a.Locator.Anchor) > 256 || len(a.Locator.Encoding) > 64 || a.Locator.Ratio < 0 || a.Locator.Ratio > 1)) {
			fail(w, 400, "标注无效")
			return
		}
		tx, err := s.db.BeginTx(r.Context(), nil)
		if err != nil {
			storageError(w, err)
			return
		}
		defer tx.Rollback()
		reader, err := ensureReader(tx, session.readerID)
		if err != nil {
			storageError(w, err)
			return
		}
		var raw string
		var previous annotation
		err = tx.QueryRow("SELECT payload FROM annotations WHERE reader_id=? AND book_id=? AND uid=?", reader, id, a.UID).Scan(&raw)
		exists := err == nil
		if exists {
			err = json.Unmarshal([]byte(raw), &previous)
		} else if err == sql.ErrNoRows {
			err = nil
		}
		if err != nil {
			storageError(w, err)
			return
		}
		if a.MutationID != "" {
			if (exists && previous.MutationID == a.MutationID) || (!exists && a.Delete) {
				reply(w, map[string]any{"ok": true, "mark": previous})
				return
			}
		}
		if !a.Delete && a.ContentVersion != version {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			reply(w, map[string]any{"error": "文件已更新，请重新打开后重新定位笔记", "version": version, "current": previous})
			return
		}
		if a.MutationID != "" {
			if a.Revision != previous.Revision || (!exists && a.Revision > 0) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(409)
				reply(w, map[string]any{"error": "笔记已在其他设备修改或删除", "current": previous})
				return
			}
		}
		a.Revision = previous.Revision + 1
		a.ReaderKey = ""
		if a.Delete {
			_, err = tx.Exec("DELETE FROM annotations WHERE reader_id=? AND book_id=? AND uid=?", reader, id, a.UID)
		} else {
			a.Note = strings.TrimSpace(a.Note)
			b, _ := json.Marshal(a)
			_, err = tx.Exec(`INSERT OR REPLACE INTO annotations VALUES(?,?,?,?,?,?)`, reader, id, a.UID, version, string(b), time.Now().UnixMilli())
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			storageError(w, err)
			return
		}
		if a.MutationID != "" {
			reply(w, map[string]any{"ok": true, "mark": a})
		} else {
			reply(w, true)
		}
		return
	}
	out, err := s.annotationList(session, id)
	if err != nil {
		storageError(w, err)
		return
	}
	reply(w, out)
}

// A collection query must apply the same catalog grants as opening a book.
func (s *Server) annotationLibrary(w http.ResponseWriter, r *http.Request, session Session) {
	q := r.URL.Query()
	term := strings.TrimSpace(q.Get("q"))
	offset, err := strconv.Atoi("0" + q.Get("offset"))
	if err != nil || offset < 0 || len(term) > 512 {
		fail(w, 400, "搜索条件无效")
		return
	}
	const pageSize = 30
	type result struct {
		ID    int64
		Title string
		Mark  json.RawMessage
	}
	items := []result{}
	query := `SELECT b.id,b.title,a.payload FROM annotations a JOIN books b ON b.id=a.book_id
	WHERE ` + bookAccess + ` AND a.reader_id=(SELECT id FROM readers WHERE public_key=?)
	AND instr(lower(b.title||char(10)||coalesce(json_extract(a.payload,'$.Note'),'')||char(10)||coalesce(json_extract(a.payload,'$.Quote'),'')),lower(?))>0
	ORDER BY a.updated DESC,b.id,a.uid LIMIT ? OFFSET ?`
	err = readRowsContext(r.Context(), s.db, query, func(rows *sql.Rows) error {
		var item result
		var raw string
		if err := rows.Scan(&item.ID, &item.Title, &raw); err != nil {
			return err
		}
		item.Mark = json.RawMessage(raw)
		items = append(items, item)
		return nil
	}, session.Admin, session.readerID, session.readerID, term, pageSize+1, offset)
	if err != nil {
		storageError(w, err)
		return
	}
	more := len(items) > pageSize
	if more {
		items = items[:pageSize]
	}
	reply(w, map[string]any{"items": items, "more": more})
}

func (s *Server) annotationList(session Session, id int64) ([]json.RawMessage, error) {
	out := []json.RawMessage{}
	err := readRows(s.db, `SELECT payload FROM annotations WHERE reader_id=(SELECT id FROM readers WHERE public_key=?) AND book_id=? ORDER BY updated DESC`, func(rows *sql.Rows) error {
		var raw string
		if e := rows.Scan(&raw); e != nil {
			return e
		}
		out = append(out, json.RawMessage(raw))
		return nil
	}, session.readerID, id)
	return out, err
}

// A visit reports a cumulative counter. Replaying an older snapshot cannot add
// time twice or overwrite the most recent position on another device.
func (s *Server) offlineTime(w http.ResponseWriter, r *http.Request, session Session) {
	var in struct {
		ID, ElapsedMS                    int64
		ReaderKey, Visit, ContentVersion string
	}
	if !decode(w, r, &in) {
		return
	}
	if in.ReaderKey != progressKey(session) || len(in.Visit) < 8 || len(in.Visit) > 80 || in.ElapsedMS < 1 || in.ElapsedMS > 86400000 {
		fail(w, 400, "离线时长无效")
		return
	}
	version, ok := s.progressTarget(session, "book", in.ID)
	if !ok || version != in.ContentVersion {
		fail(w, 404, "资源已变更")
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		storageError(w, err)
		return
	}
	defer tx.Rollback()
	reader, err := ensureReader(tx, session.readerID)
	if err != nil {
		storageError(w, err)
		return
	}
	var prev int64
	err = tx.QueryRow("SELECT coalesce(max(elapsed),0) FROM offline_time WHERE reader_id=? AND book_id=? AND visit=?", reader, in.ID, in.Visit).Scan(&prev)
	if err == nil && in.ElapsedMS > prev {
		now := time.Now().UnixMilli()
		_, err = tx.Exec("INSERT OR REPLACE INTO offline_time VALUES(?,?,?,?,?)", reader, in.ID, in.Visit, in.ElapsedMS, now)
		if err == nil {
			_, err = tx.Exec(`INSERT INTO reading(reader_id,book_id,position,opened_ms,revision,duration_ms) VALUES(?,?,0,?,0,?) ON CONFLICT(reader_id,book_id) DO UPDATE SET duration_ms=reading.duration_ms+excluded.duration_ms`, reader, in.ID, now, in.ElapsedMS-prev)
		}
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
