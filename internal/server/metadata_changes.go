package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

const governanceSchema = `
CREATE TABLE IF NOT EXISTS ai_config (id INTEGER PRIMARY KEY CHECK(id=1), config TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS ai_jobs (
 id INTEGER PRIMARY KEY, kind TEXT NOT NULL, scope TEXT NOT NULL, selection TEXT NOT NULL, status TEXT NOT NULL,
 created INTEGER NOT NULL, cursor TEXT NOT NULL DEFAULT '', total INTEGER NOT NULL DEFAULT 0,
 done INTEGER NOT NULL DEFAULT 0, calls INTEGER NOT NULL DEFAULT 0, tokens INTEGER NOT NULL DEFAULT 0,
 error TEXT NOT NULL DEFAULT '', model TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS ai_queue ON ai_jobs(status,id);
CREATE TABLE IF NOT EXISTS ai_suggestions (
 id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, source TEXT NOT NULL, target TEXT NOT NULL,
 reason TEXT NOT NULL, confidence REAL NOT NULL, count INTEGER NOT NULL, evidence TEXT NOT NULL,
 fingerprint TEXT NOT NULL, status TEXT NOT NULL, job_id INTEGER NOT NULL REFERENCES ai_jobs(id),
 UNIQUE(kind,source));
CREATE INDEX IF NOT EXISTS ai_review ON ai_suggestions(status,kind,id);
CREATE TABLE IF NOT EXISTS metadata_changes (
 id INTEGER PRIMARY KEY, kind TEXT NOT NULL, names TEXT NOT NULL, actor TEXT NOT NULL,
 origin TEXT NOT NULL, count INTEGER NOT NULL, created INTEGER NOT NULL, undone INTEGER NOT NULL DEFAULT 0,
 deleted INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS metadata_change_items (
 change_id INTEGER NOT NULL REFERENCES metadata_changes(id), book_id INTEGER NOT NULL REFERENCES books(id),
 before_value TEXT NOT NULL, after_value TEXT NOT NULL, mappings TEXT NOT NULL, PRIMARY KEY(change_id,book_id));
CREATE INDEX IF NOT EXISTS changes_by_book ON metadata_change_items(book_id,change_id);
CREATE TABLE IF NOT EXISTS metadata_aliases (
 id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, source TEXT NOT NULL, target TEXT NOT NULL,
 change_id INTEGER NOT NULL REFERENCES metadata_changes(id), UNIQUE(kind,source));
`

var errStaleChange = errors.New("所选建议已处理或已被新建议替换，请重新选择")
var errAlreadyUndone = errors.New("所选变更已撤销、已删除或不存在，请刷新变更历史")
var errBookOffline = errors.New("关联书籍已离线，请恢复书籍并重扫书库后再撤销")
var errLaterChange = errors.New("同一书籍的该分类还有后续变更，请先撤销较新的变更。如记录已删除，请先恢复记录")
var errFieldChanged = errors.New("书籍当前分类与变更记录不一致，无法安全撤销")
var errAliasConflict = errors.New("已有别名指向其他名称，请先删除旧规则或取消保存别名")

type groupChange struct {
	Kind, Actor string
	BookID      int64
	Names       map[string]string
	Count       int
	Suggestions []int64
	Ignored     []int64
	Remember    bool
	Automatic   bool
	Cleanup     bool
}

func fieldValue(book Book, kind string) string {
	switch kind {
	case "titles":
		return book.DisplayName
	case "authors":
		data, _ := json.Marshal(book.Authors)
		return string(data)
	case "series":
		return book.Series
	default:
		return book.Publisher
	}
}

func decide(ctx context.Context, tx *sql.Tx, ids []int64, status string) error {
	for _, id := range ids {
		res, err := tx.ExecContext(ctx, `UPDATE ai_suggestions SET status=? WHERE id=? AND status='pending'`, status, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errStaleChange
		}
	}
	return nil
}

func (c groupChange) record(ctx context.Context, tx *sql.Tx) (int64, error) {
	origin := "manual"
	if c.Cleanup {
		origin = "cleanup"
	} else if c.Automatic {
		origin = "ai_auto"
	} else if len(c.Suggestions) > 0 {
		origin = "ai"
	}
	names, err := json.Marshal(c.Names)
	if err != nil {
		return 0, err
	}
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO metadata_changes(kind,names,actor,origin,count,created) VALUES(?,?,?,?,?,?) RETURNING id`, c.Kind, string(names), c.Actor, origin, c.Count, time.Now().UnixMilli()).Scan(&id)
	if err != nil {
		return 0, err
	}
	if err = decide(ctx, tx, c.Suggestions, "accepted"); err != nil {
		return 0, err
	}
	if err = decide(ctx, tx, c.Ignored, "ignored"); err != nil {
		return 0, err
	}
	for old, target := range c.Names {
		if _, err = tx.ExecContext(ctx, `DELETE FROM ai_suggestions WHERE kind=? AND source=? AND status!='accepted'`, c.Kind, old); err != nil {
			return 0, err
		}
		if c.Remember && target != unknownGroup[c.Kind] {
			var existing string
			err = tx.QueryRowContext(ctx, `SELECT target FROM metadata_aliases WHERE kind=? AND source=?`, c.Kind, old).Scan(&existing)
			if err == nil {
				if existing != target {
					return 0, errAliasConflict
				}
				continue
			}
			if err != sql.ErrNoRows {
				return 0, err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO metadata_aliases(kind,source,target,change_id) VALUES(?,?,?,?)`, c.Kind, old, target, id); err != nil {
				return 0, err
			}
		}
	}
	return id, nil
}

var errStaleSelection = errors.New("所选记录已发生变化，请刷新后重新选择")

func (s *Server) updateSelection(ctx context.Context, query string, ids []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, query, string(raw))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != int64(len(ids)) {
		return errStaleSelection
	}
	return tx.Commit()
}

// writeMu protects the book snapshot while normal readers keep using the old index.
func (s *Server) undoChange(ctx context.Context, ids ...int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Later snapshots must be undone first, including multiple edits to the same book.
	slices.Sort(ids)
	slices.Reverse(ids)
	restored := map[int64]Book{}
	kinds := map[string]bool{}
	for _, id := range ids {
		if err := s.undoSnapshot(ctx, tx, id, restored, kinds); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.publishMetadata(kinds, restored)
	return nil
}

func (s *Server) undoSnapshot(ctx context.Context, tx *sql.Tx, id int64, restored map[int64]Book, kinds map[string]bool) error {
	var kind, origin, names string
	err := tx.QueryRowContext(ctx, `UPDATE metadata_changes SET undone=? WHERE id=? AND undone=0 AND deleted=0 RETURNING kind,origin,names`, time.Now().UnixMilli(), id).Scan(&kind, &origin, &names)
	if err == sql.ErrNoRows {
		return errAlreadyUndone
	}
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT i.book_id,i.before_value,i.after_value,i.mappings,EXISTS(
 SELECT 1 FROM metadata_change_items later JOIN metadata_changes c ON c.id=later.change_id
 WHERE later.book_id=i.book_id AND later.change_id>i.change_id AND c.kind=? AND c.undone=0)
 FROM metadata_change_items i WHERE i.change_id=?`, kind, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	kinds[kind] = true
	for rows.Next() {
		var bookID int64
		var before, after, mappings string
		var later bool
		if err = rows.Scan(&bookID, &before, &after, &mappings, &later); err != nil {
			return err
		}
		b, ok := restored[bookID]
		if !ok {
			b, ok = s.books[bookID]
			if !ok {
				return errBookOffline
			}
		}
		if kind == "series" && !b.supportsSeries() {
			continue
		}
		if later {
			return errLaterChange
		}
		if fieldValue(b, kind) != after {
			return errFieldChanged
		}
		switch kind {
		case "titles":
			b.DisplayName = before
		case "authors":
			b.Authors = nil
			if err = json.Unmarshal([]byte(before), &b.Authors); err != nil {
				return err
			}
		case "publishers":
			b.Publisher = before
		case "series":
			b.Series = before
		}
		metadata, terms, err := b.indexFields()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE books SET metadata=?,search_text=?,title=? WHERE id=?`, metadata, terms, strings.ToLower(b.displayTitle()), bookID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM book_renames WHERE book_id=? AND kind=?`, bookID, kind); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO book_renames(book_id,kind,original,name) SELECT ?,?,key,value FROM json_each(?)`, bookID, kind, mappings); err != nil {
			return err
		}
		restored[bookID] = b
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM metadata_aliases WHERE change_id=?`, id); err != nil {
		return err
	}
	// Reuse the original fingerprint so an unchanged incremental scan respects the undo.
	if origin == "ai_auto" {
		if _, err = tx.ExecContext(ctx, `UPDATE ai_suggestions SET status='ignored'
 WHERE kind=? AND status='accepted' AND (source,target) IN (SELECT key,value FROM json_each(?))`, kind, names); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) publishMetadata(kinds map[string]bool, restored map[int64]Book) {
	// Re-index just the affected works. Other works may have joined the same destination since the change.
	affected := map[*homeLibrary]*homeLibrary{}
	for _, b := range restored {
		lib := s.home[b.Library]
		work := workPath(b)
		if affected[lib] == nil {
			affected[lib] = &homeLibrary{editions: map[string][]int64{}}
		}
		affected[lib].editions[work] = slices.Clone(lib.editions[work])
	}
	order := s.titleOrder()
	for lib, partial := range affected {
		s.indexGroups(partial)
		if kinds["titles"] {
			s.metadataGroup(lib, "titles")
			s.metadataGroup(partial, "titles")
		}
		// Locate old entries while the browse lists still have their original sort keys.
		for field, names := range partial.groups {
			if !kinds["titles"] && !kinds[field] {
				continue
			}
			groups := lib.groups[field]
			for name, old := range names {
				ids := groups[name]
				if field == "titles" || len(old) > 100 {
					ids = slices.DeleteFunc(ids, func(id int64) bool { return partial.editions[workPath(s.books[id])] != nil })
				} else {
					for _, id := range old {
						if pos, ok := slices.BinarySearchFunc(ids, id, order); ok {
							ids = slices.Delete(ids, pos, pos+1)
						}
					}
				}
				if len(ids) == 0 {
					delete(groups, name)
				} else {
					groups[name] = ids
				}
			}
		}
	}
	for id, b := range restored {
		s.books[id] = b
	}
	for lib, partial := range affected {
		s.indexGroups(partial)
		if kinds["titles"] {
			s.metadataGroup(partial, "titles")
		}
		for work, ids := range partial.editions {
			lib.editions[work] = ids
		}
		for field, names := range partial.groups {
			if !kinds["titles"] && !kinds[field] {
				continue
			}
			for name, ids := range names {
				list := lib.groups[field][name]
				if field == "titles" {
					list = append(list, ids...)
				} else if len(ids) > 100 {
					list = append(list, ids...)
					slices.SortFunc(list, order)
				} else {
					for _, id := range ids {
						pos, _ := slices.BinarySearchFunc(list, id, order)
						list = slices.Insert(list, pos, id)
					}
				}
				lib.groups[field][name] = list
			}
		}
	}
	for kind := range kinds {
		delete(s.adminGroups, kind)
	}
}
