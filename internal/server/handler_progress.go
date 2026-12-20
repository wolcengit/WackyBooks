package server

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Keep old rows and foreign keys intact. Some databases have already recreated
// one of these tables during an earlier migration.
func upgradeProgress(tx *sql.Tx) error {
	for _, table := range []string{"reading", "audio_playback"} {
		columns := []string{"revision INTEGER NOT NULL DEFAULT 1", "mutation TEXT NOT NULL DEFAULT ''", "content_version TEXT NOT NULL DEFAULT ''"}
		if table == "reading" {
			columns = append(columns, "locator TEXT NOT NULL DEFAULT ''")
		}
		for _, column := range columns {
			var exists bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name=?)", table, strings.Fields(column)[0]).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				if _, err := tx.Exec("ALTER TABLE " + table + " ADD COLUMN " + column); err != nil {
					return err
				}
			}
		}
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS reading_receipts(reader_id INTEGER NOT NULL REFERENCES readers(id) ON DELETE CASCADE, mutation TEXT NOT NULL, received INTEGER NOT NULL, PRIMARY KEY(reader_id,mutation));
 CREATE INDEX IF NOT EXISTS receipts_by_time ON reading_receipts(received);
 PRAGMA user_version=23;`); err != nil {
		return err
	}
	return tx.Commit()
}

func digestKey(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value)))[:32] }
func progressKey(s Session) string  { return digestKey("reader:" + s.readerID) }

type textPosition struct {
	Offset      int64
	Fingerprint uint32
}

type location struct {
	V        int
	CFI      string        `json:",omitempty"`
	Ratio    float64       `json:",omitempty"`
	Encoding string        `json:",omitempty"`
	Anchor   string        `json:",omitempty"`
	Text     *textPosition `json:",omitempty"`
}

func (l *location) valid() bool {
	return l == nil || (l.V == 1 && l.Ratio >= 0 && l.Ratio <= 1 && len(l.CFI) <= 2048 &&
		len(l.Anchor) <= 256 && len(l.Encoding) <= 64 &&
		(l.Text == nil || (l.Text.Offset >= 0 && l.Text.Offset <= 1<<40)))
}

type progressRecord struct {
	Device                     string `json:",omitempty"`
	Revision                   int64
	Position, Duration         float64
	DurationMS                 int64
	Progress                   *int
	Opened                     time.Time
	Locator                    *location
	ContentVersion, MutationID string
	Changed                    bool
}
type progressWrite struct {
	Device                                string
	ID                                    int64
	BaseRevision                          *int64
	ReaderKey, MutationID, ContentVersion string
	Position, Duration                    float64
	ElapsedMS                             int64
	Progress                              *int
	Locator                               *location
	Heartbeat                             bool
}

func (s *Server) progressTarget(session Session, kind string, id int64) (string, bool) {
	if kind == "track" {
		var stamp string
		err := s.db.QueryRow("SELECT stamp FROM audio_tracks a WHERE id=? AND "+audioAccess, id, session.Admin, session.readerID).Scan(&stamp)
		return digestKey(stamp), err == nil
	}
	book, ok := s.accessibleBook(session, id)
	return digestKey(book.Path + "|" + book.Added.UTC().Format(time.RFC3339Nano)), kind == "book" && ok
}

type progressDB interface{ QueryRow(string, ...any) *sql.Row }

func currentProgress(db progressDB, reader, kind string, id int64, version string) (progressRecord, error) {
	p := progressRecord{ContentVersion: version}
	var stamp, locator string
	var updated int64
	var err error
	if kind == "track" {
		err = db.QueryRow(`SELECT revision,mutation,content_version,position,duration,updated FROM audio_playback WHERE reader_id=(SELECT id FROM readers WHERE public_key=?) AND track_id=?`, reader, id).Scan(&p.Revision, &p.MutationID, &stamp, &p.Position, &p.Duration, &updated)
	} else {
		err = db.QueryRow(`SELECT revision,mutation,content_version,position,progress,opened_ms,duration_ms,locator FROM reading WHERE reader_id=(SELECT id FROM readers WHERE public_key=?) AND book_id=?`, reader, id).Scan(&p.Revision, &p.MutationID, &stamp, &p.Position, &p.Progress, &updated, &p.DurationMS, &locator)
	}
	if err == sql.ErrNoRows {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	p.Opened = fromMillis(updated)
	if p.MutationID != "" {
		e := db.QueryRow("SELECT device FROM progress_devices WHERE reader_id=(SELECT id FROM readers WHERE public_key=?) AND kind=? AND resource_id=? AND mutation=?", reader, kind, id, p.MutationID).Scan(&p.Device)
		if e != nil && e != sql.ErrNoRows {
			return p, e
		}
	}
	p.Changed = stamp != "" && stamp != version
	if locator != "" && !p.Changed {
		err = json.Unmarshal([]byte(locator), &p.Locator)
	}
	return p, err
}
func (s *Server) readProgress(w http.ResponseWriter, r *http.Request, session Session) {
	q := r.URL.Query()
	id, _ := strconv.ParseInt(q.Get("id"), 10, 64)
	kind := q.Get("kind")
	version, ok := s.progressTarget(session, kind, id)
	if !ok {
		fail(w, 404, "资源不可用")
		return
	}
	if q.Get("history") == "1" {
		history := []json.RawMessage{}
		err := readRows(s.db, "SELECT payload FROM progress_history WHERE reader_id=(SELECT id FROM readers WHERE public_key=?) AND kind=? AND resource_id=? ORDER BY revision DESC LIMIT 20", func(rows *sql.Rows) error {
			var raw string
			if e := rows.Scan(&raw); e != nil {
				return e
			}
			var rec progressRecord
			if json.Unmarshal([]byte(raw), &rec) == nil && rec.ContentVersion == version {
				history = append(history, json.RawMessage(raw))
			}
			return nil
		}, session.readerID, kind, id)
		if err != nil {
			storageError(w, err)
			return
		}
		reply(w, history)
		return
	}
	p, err := currentProgress(s.db, session.readerID, kind, id, version)
	if err != nil {
		storageError(w, err)
		return
	}
	reply(w, p)
}

// s.api holds writeMu and mu. The read/compare/write is one transaction,
// including first insert, and remains serialized with legacy clients.
func (s *Server) writeProgress(w http.ResponseWriter, r *http.Request, session Session) {
	var in progressWrite
	if !decode(w, r, &in) {
		return
	}
	if r.URL.Query().Get("sync") != "1" || in.ReaderKey != progressKey(session) || in.BaseRevision == nil || *in.BaseRevision < 0 || len(in.MutationID) < 8 || len(in.MutationID) > 80 || in.Position < 0 || in.ElapsedMS < 0 || in.ElapsedMS > 30000 || (in.Progress != nil && (*in.Progress < 0 || *in.Progress > 100)) {
		fail(w, 400, "同步请求无效")
		return
	}
	kind, id := "book", in.ID
	if r.URL.Path == "/api/audio/progress" {
		kind = "track"
		id, _ = strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if in.Heartbeat || in.Duration <= 0 || in.Position > in.Duration || in.Duration > 31536000 || in.Locator != nil {
			fail(w, 400, "播放进度无效")
			return
		}
	} else if in.Position != math.Trunc(in.Position) || in.Position > 1<<40 {
		fail(w, 400, "阅读位置无效")
		return
	}
	version, ok := s.progressTarget(session, kind, id)
	if !ok {
		fail(w, 404, "资源不可用")
		return
	}
	locator := ""
	if l := in.Locator; l != nil {
		if !l.valid() {
			fail(w, 400, "定位信息无效")
			return
		}
		raw, _ := json.Marshal(l)
		locator = string(raw)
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
	p, err := currentProgress(tx, session.readerID, kind, id, version)
	if err != nil {
		storageError(w, err)
		return
	}
	if p.MutationID == in.MutationID && version == in.ContentVersion {
		reply(w, p)
		return
	}
	if *in.BaseRevision != p.Revision || version != in.ContentVersion {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		reply(w, map[string]any{"error": "另一台设备已更新进度", "current": p})
		return
	}
	if limit := s.books[id].Pages; kind == "book" && limit > 0 && in.Position >= float64(limit) {
		fail(w, 400, "阅读位置无效")
		return
	}
	now := time.Now().UnixMilli()
	if kind == "track" {
		_, err = tx.Exec(`INSERT INTO audio_playback(reader_id,track_id,position,duration,updated,revision,mutation,content_version) VALUES(?,?,?,?,?,?,?,?)
 ON CONFLICT(reader_id,track_id) DO UPDATE SET position=excluded.position,duration=excluded.duration,updated=excluded.updated,revision=excluded.revision,mutation=excluded.mutation,content_version=excluded.content_version`, reader, id, in.Position, in.Duration, now, p.Revision+1, in.MutationID, version)
	} else {
		if in.Heartbeat {
			result, e := tx.Exec("INSERT OR IGNORE INTO reading_receipts VALUES(?,?,?)", reader, in.MutationID, now)
			if e != nil {
				storageError(w, e)
				return
			}
			if n, _ := result.RowsAffected(); n == 0 {
				reply(w, p)
				return
			}
			if _, e = tx.Exec("DELETE FROM reading_receipts WHERE received<?", now-3600000); e != nil {
				storageError(w, e)
				return
			}
			_, err = tx.Exec(`INSERT INTO reading(reader_id,book_id,position,opened_ms,revision) VALUES(?,?,0,?,0)
 ON CONFLICT(reader_id,book_id) DO UPDATE SET duration_ms=reading.duration_ms+min(?,max(0,excluded.opened_ms-reading.opened_ms)),opened_ms=max(reading.opened_ms,excluded.opened_ms)`, reader, id, now, in.ElapsedMS)
		} else {
			_, err = tx.Exec(`INSERT INTO reading(reader_id,book_id,position,progress,opened_ms,revision,mutation,content_version,locator) VALUES(?,?,?,?,?,?,?,?,?)
 ON CONFLICT(reader_id,book_id) DO UPDATE SET position=excluded.position,progress=excluded.progress,revision=excluded.revision,mutation=excluded.mutation,content_version=excluded.content_version,locator=excluded.locator,
 duration_ms=reading.duration_ms+min(?,max(0,excluded.opened_ms-reading.opened_ms)),opened_ms=max(reading.opened_ms,excluded.opened_ms)`, reader, id, in.Position, in.Progress, now, p.Revision+1, in.MutationID, version, locator, in.ElapsedMS)
		}
	}
	if err == nil && !in.Heartbeat && len(in.Device) <= 120 {
		_, err = tx.Exec(`INSERT OR REPLACE INTO progress_devices(reader_id,kind,resource_id,mutation,device) VALUES(?,?,?,?,?)`, reader, kind, id, in.MutationID, strings.TrimSpace(in.Device))
	}
	if err == nil {
		p, err = currentProgress(tx, session.readerID, kind, id, version)
	}
	if err == nil && !in.Heartbeat {
		raw, _ := json.Marshal(p)
		_, err = tx.Exec("INSERT OR REPLACE INTO progress_history VALUES(?,?,?,?,?)", reader, kind, id, p.Revision, string(raw))
		if err == nil {
			_, err = tx.Exec("DELETE FROM progress_history WHERE reader_id=? AND kind=? AND resource_id=? AND revision<=?", reader, kind, id, p.Revision-20)
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		storageError(w, err)
		return
	}
	reply(w, p)
}
