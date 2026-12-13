package server

import (
	"cmp"
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

type groupSummary struct {
	ID    int64 `json:",omitempty"`
	Name  string
	Count int
}

var unknownGroup = map[string]string{"authors": "未知作者", "publishers": "未知出版社", "series": "未知系列"}

// Aggregate the existing per-work browse index once per kind and scan.
func (s *Server) groupSummaries(kind string) []groupSummary {
	if items, ok := s.adminGroups[kind]; ok {
		return items
	}
	counts := make(map[string]int)
	for _, lib := range s.home {
		for name, ids := range lib.groups[kind] {
			counts[name] += len(ids)
		}
	}
	items := make([]groupSummary, 0, len(counts))
	for name, count := range counts {
		items = append(items, groupSummary{Name: name, Count: count})
	}
	c := collate.New(language.Chinese)
	slices.SortFunc(items, func(a, b groupSummary) int {
		return cmp.Or(c.CompareString(a.Name, b.Name), strings.Compare(a.Name, b.Name))
	})
	if s.adminGroups == nil {
		s.adminGroups = make(map[string][]groupSummary)
	}
	s.adminGroups[kind] = items
	return items
}

func (s *Server) libraryGroups(w http.ResponseWriter, r *http.Request, session Session) {
	p := r.URL.Query()
	kind, query := p.Get("kind"), strings.ToLower(strings.TrimSpace(p.Get("q")))
	if kind == "tags" {
		s.adminTagPage(w, r, session, query)
		return
	}
	if unknownGroup[kind] == "" {
		fail(w, 400, "无效的书目分类")
		return
	}
	items := s.groupSummaries(kind)
	if query != "" {
		filtered := []groupSummary{}
		for _, item := range items {
			if strings.Contains(strings.ToLower(item.Name), query) {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	page, pages, start, end := adminPage(p.Get("page"), len(items))
	reply(w, map[string]any{"items": items[start:end], "page": page, "pages": pages, "total": len(items)})
}

func (s *Server) adminTagPage(w http.ResponseWriter, r *http.Request, session Session, query string) {
	const from = ` FROM tags WHERE reader_id=(SELECT id FROM readers WHERE public_key=?) AND instr(lower(name),?)>0`
	var total int
	if err := s.db.QueryRowContext(r.Context(), "SELECT count(*)"+from, session.readerID, query).Scan(&total); err != nil {
		storageError(w, err)
		return
	}
	page, pages, start, end := adminPage(r.URL.Query().Get("page"), total)
	items := []groupSummary{}
	var seen map[int64]bool
	err := readRowsContext(r.Context(), s.db, `SELECT t.id,t.name,bt.book_id FROM (SELECT id,name`+from+`
 ORDER BY name,id LIMIT ? OFFSET ?) t LEFT JOIN book_tags bt ON bt.tag_id=t.id ORDER BY t.name,t.id`, func(rows *sql.Rows) error {
		var item groupSummary
		var id sql.NullInt64
		if err := rows.Scan(&item.ID, &item.Name, &id); err != nil {
			return err
		}
		if len(items) == 0 || items[len(items)-1].ID != item.ID {
			items = append(items, item)
			seen = map[int64]bool{}
		}
		if book, ok := s.books[id.Int64]; id.Valid && ok {
			work := s.home[book.Library].editions[workPath(book)][0]
			if !seen[work] {
				seen[work] = true
				items[len(items)-1].Count++
			}
		}
		return nil
	}, session.readerID, query, end-start, start)
	if err != nil {
		storageError(w, err)
		return
	}
	reply(w, map[string]any{"items": items, "page": page, "pages": pages, "total": total})
}

type groupUpdate struct {
	book     Book
	sources  []string
	coauthor bool
}

func (s *Server) renameGroup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind, Old, Name string
		Names           []string
		Merge           bool
	}
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	deleting := r.Method == http.MethodDelete
	if deleting {
		in.Name = unknownGroup[in.Kind]
	}
	if unknownGroup[in.Kind] == "" || in.Name == "" || utf8.RuneCountInString(in.Name) > 200 || strings.ContainsFunc(in.Name, unicode.IsControl) {
		fail(w, 400, "请填写 1 到 200 个字符的有效名称")
		return
	}
	batch := in.Names != nil
	if !batch {
		in.Names = []string{in.Old}
	} else if in.Old != "" || len(in.Names) == 0 || (!deleting && !in.Merge) {
		fail(w, 400, "请选择要合并或删除的分类")
		return
	}
	names := make(map[string]string, len(in.Names))
	for _, old := range in.Names {
		if old == "" {
			fail(w, 400, "请选择有效的分类")
			return
		}
		names[old] = in.Name
	}
	found := make(map[string]bool)
	var target bool
	for _, lib := range s.home {
		group := lib.groups[in.Kind]
		for old := range names {
			if len(group[old]) > 0 {
				found[old] = true
			}
		}
		target = target || len(group[in.Name]) > 0
	}
	if len(found) != len(names) {
		fail(w, 404, "分类不存在，请刷新后重试")
		return
	}
	// The destination may be selected too, including the unknown group on delete.
	delete(names, in.Name)
	if len(names) == 0 {
		if deleting {
			fail(w, 400, "不能删除未知分类")
		} else {
			reply(w, true)
		}
		return
	}
	if target && !deleting && !in.Merge {
		fail(w, 409, "名称已存在")
		return
	}
	if !target && in.Merge && !batch && !deleting {
		fail(w, 404, "合并目标已不存在，请刷新后重试")
		return
	}
	updates := map[int64]groupUpdate{}
	merged := make(map[*homeLibrary][]int64)
	for _, lib := range s.home {
		group := lib.groups[in.Kind]
		var lists [][]int64
		for old := range names {
			if ids := group[old]; len(ids) > 0 {
				lists = append(lists, ids)
			}
		}
		if len(lists) == 0 {
			continue
		}
		// Several selected authors or formats can refer to the same work.
		seen := make(map[string]bool)
		for _, ids := range lists {
			for _, first := range ids {
				work := workPath(s.books[first])
				if seen[work] {
					continue
				}
				seen[work] = true
				for _, id := range lib.editions[work] {
					book := s.books[id]
					coauthor := target && in.Kind == "authors" && slices.ContainsFunc(book.Authors, func(a string) bool {
						return strings.TrimSpace(a) == in.Name
					})
					if sources := book.renameMetadata(in.Kind, names); len(sources) != 0 {
						updates[id] = groupUpdate{book, sources, coauthor}
					}
				}
			}
		}
		if existing := group[in.Name]; len(existing) > 0 {
			lists = append(lists, existing)
		}
		merged[lib] = lists[0]
		if len(lists) > 1 {
			merged[lib] = s.sortedWorks(slices.Concat(lists...))
		}
	}
	if len(updates) == 0 {
		fail(w, 404, "分类不存在，请刷新后重试")
		return
	}
	// writeMu serializes scans and edits. Readers can still use the old index during the transaction.
	s.mu.Unlock()
	err := s.saveGroupRename(r, updates, in.Kind, in.Name)
	s.mu.Lock()
	if err != nil {
		storageError(w, err)
		return
	}
	for id, update := range updates {
		s.books[id] = update.book
	}
	for lib, ids := range merged {
		group := lib.groups[in.Kind]
		group[in.Name] = ids
		for old := range names {
			delete(group, old)
		}
	}
	delete(s.adminGroups, in.Kind)
	reply(w, true)
}

// Return only source names actually present on this edition for scan corrections.
func (b *Book) renameMetadata(kind string, names map[string]string) []string {
	var sources []string
	lookup := func(value string) string {
		key := cmp.Or(strings.TrimSpace(value), unknownGroup[kind])
		if names[key] != "" {
			sources = append(sources, key)
		}
		return names[key]
	}
	switch kind {
	case "publishers":
		if name := lookup(b.Publisher); name != "" {
			b.Publisher = name
		}
	case "series":
		if name := lookup(b.Series); name != "" {
			b.Series = name
		}
	case "authors":
		named, changed := false, false
		for i, a := range b.Authors {
			if strings.TrimSpace(a) == "" {
				continue
			}
			named = true
			if name := lookup(a); name != "" {
				if !changed {
					b.Authors = slices.Clone(b.Authors)
				}
				b.Authors[i] = name
				changed = true
			}
		}
		if !named {
			if name := lookup(""); name != "" {
				b.Authors = []string{name}
			}
		}
		if changed {
			seen := make(map[string]bool)
			b.Authors = slices.DeleteFunc(b.Authors, func(a string) bool {
				key := strings.TrimSpace(a)
				duplicate := seen[key]
				seen[key] = true
				return duplicate
			})
		}
	}
	return sources
}

func (s *Server) saveGroupRename(r *http.Request, updates map[int64]groupUpdate, kind, name string) error {
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	save, err := tx.PrepareContext(ctx, `UPDATE books SET metadata=?,search_text=? WHERE id=?`)
	if err != nil {
		return err
	}
	defer save.Close()
	// A displayed name may already represent several original names after a merge.
	remember, err := tx.PrepareContext(ctx, `INSERT INTO book_renames(book_id,kind,original,name)
 SELECT ?1,?2,?3,?3 WHERE NOT EXISTS (
 SELECT 1 FROM book_renames WHERE book_id=?1 AND kind=?2 AND name=?3)
 ON CONFLICT(book_id,kind,original) DO NOTHING`)
	if err != nil {
		return err
	}
	defer remember.Close()
	rename, err := tx.PrepareContext(ctx, `UPDATE book_renames SET name=? WHERE book_id=? AND kind=? AND name=?`)
	if err != nil {
		return err
	}
	defer rename.Close()
	for id, update := range updates {
		metadata, terms, err := update.book.indexFields()
		if err != nil {
			return err
		}
		// Preserve an existing coauthor's own mapping before the two names coincide.
		if update.coauthor {
			if _, err := remember.ExecContext(ctx, id, kind, name); err != nil {
				return err
			}
		}
		for _, old := range update.sources {
			if _, err := remember.ExecContext(ctx, id, kind, old); err != nil {
				return err
			}
			if _, err := rename.ExecContext(ctx, name, id, kind, old); err != nil {
				return err
			}
		}
		if _, err := save.ExecContext(ctx, metadata, terms, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Reapply only corrections to the same file and source value, never to new books.
func applyBookRenames(tx *sql.Tx, books map[string]Book, libraryID int64) error {
	rows, err := tx.Query(`SELECT b.public_key,r.kind,r.original,r.name FROM book_renames r
 JOIN books b ON b.id=r.book_id WHERE ?=0 OR b.library_id=? ORDER BY r.book_id,r.kind`, libraryID, libraryID)
	if err != nil {
		return err
	}
	defer rows.Close()
	// Apply each set simultaneously: a new author name may itself be an old name.
	var key, kind string
	names := map[string]string{}
	apply := func() {
		if b, ok := books[key]; ok && len(b.renameMetadata(kind, names)) != 0 {
			books[key] = b
		}
		clear(names)
	}
	for rows.Next() {
		var nextKey, nextKind, old, name string
		if err := rows.Scan(&nextKey, &nextKind, &old, &name); err != nil {
			return err
		}
		if nextKey != key || nextKind != kind {
			apply()
			key, kind = nextKey, nextKind
		}
		names[old] = name
	}
	apply()
	return rows.Err()
}
