package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"
)

type tag struct {
	ID    int64
	Name  string
	Books []int64
}

func (s *Server) visibleTags(session Session) ([]tag, error) {
	return s.tagsFor(session, nil)
}

func (s *Server) tagsFor(session Session, books []shelfBook) ([]tag, error) {
	filter, args := associationFilter(books, "bt.book_id")
	tags := []tag{}
	err := readRows(s.db, `SELECT t.id,t.name,bt.book_id FROM tags t
 LEFT JOIN book_tags bt ON bt.tag_id=t.id`+filter+`
 WHERE t.reader_id=(SELECT id FROM readers WHERE public_key=?) ORDER BY t.name,t.id,bt.book_id`, func(rows *sql.Rows) error {
		var item tag
		var book sql.NullInt64
		if err := rows.Scan(&item.ID, &item.Name, &book); err != nil {
			return err
		}
		if len(tags) == 0 || tags[len(tags)-1].ID != item.ID {
			item.Books = []int64{}
			tags = append(tags, item)
		}
		if book.Valid {
			if _, ok := s.accessibleBook(session, book.Int64); ok {
				current := &tags[len(tags)-1]
				current.Books = append(current.Books, book.Int64)
			}
		}
		return nil
	}, append(args, session.readerID)...)
	return tags, err
}

func (s *Server) changeTag(w http.ResponseWriter, r *http.Request, session Session) {
	var in struct {
		Action, Name    string
		ID, Book, Track int64
		Assigned        bool
	}
	if !decode(w, r, &in) {
		return
	}
	switch in.Action {
	case "create", "rename":
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" || utf8.RuneCountInString(in.Name) > 60 {
			fail(w, 400, "标签名称须为 1 到 60 个字符")
			return
		}
	case "delete", "assign":
	default:
		fail(w, 400, "标签操作无效")
		return
	}
	if in.Action == "assign" || (in.Action == "create" && (in.Book != 0 || in.Track != 0)) {
		if !s.checkCollectionTarget(w, r, session, in.Book, in.Track, 404) {
			return
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		storageError(w, err)
		return
	}
	defer tx.Rollback()
	readerID, err := ensureReader(tx, session.readerID)
	if err != nil {
		storageError(w, err)
		return
	}
	if in.Action != "create" {
		err = tx.QueryRow(`SELECT id FROM tags WHERE id=? AND reader_id=?`, in.ID, readerID).Scan(&in.ID)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "标签不存在")
			return
		}
		if err != nil {
			storageError(w, err)
			return
		}
	}
	switch in.Action {
	case "create":
		err = tx.QueryRow(`INSERT INTO tags (reader_id,name) VALUES (?,?) ON CONFLICT(reader_id,name) DO NOTHING RETURNING id`, readerID, in.Name).Scan(&in.ID)
	case "rename":
		err = tx.QueryRow(`UPDATE OR IGNORE tags SET name=? WHERE id=? RETURNING id`, in.Name, in.ID).Scan(&in.ID)
	case "delete":
		_, err = tx.Exec(`DELETE FROM tags WHERE id=?`, in.ID)
	}
	if err == nil && (in.Action == "assign" || in.Action == "create") {
		add := in.Assigned || in.Action == "create"
		switch {
		case in.Track != 0 && add:
			_, err = tx.Exec(`INSERT OR IGNORE INTO audio_tags(tag_id,track_id) VALUES (?,?)`, in.ID, in.Track)
		case in.Track != 0:
			_, err = tx.Exec(`DELETE FROM audio_tags WHERE tag_id=? AND track_id=?`, in.ID, in.Track)
		case in.Book != 0 && add:
			_, err = tx.Exec(`INSERT OR IGNORE INTO book_tags(tag_id,book_id) VALUES (?,?)`, in.ID, in.Book)
		case in.Book != 0:
			_, err = tx.Exec(`DELETE FROM book_tags WHERE tag_id=? AND book_id=?`, in.ID, in.Book)
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 409, "同名标签已存在")
		return
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		storageError(w, err)
		return
	}
	if in.Track != 0 || r.URL.Query().Get("delta") == "1" {
		reply(w, in)
		return
	}
	tags, err := s.visibleTags(session)
	if err != nil {
		storageError(w, err)
		return
	}
	reply(w, tags)
}
