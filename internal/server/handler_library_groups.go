package server

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type groupSummary struct {
	ID    int64 `json:",omitempty"`
	Name  string
	Count int
}

var unknownGroup = map[string]string{"authors": "未知作者", "publishers": "未知出版社", "series": "未知系列"}

func metadataKind(kind string) bool {
	return kind == "titles" || unknownGroup[kind] != ""
}

// Build the high-cardinality name index only when an administrator requests it.
func (s *Server) metadataGroup(lib *homeLibrary, kind string) map[string][]int64 {
	if kind == "titles" && lib.groups[kind] == nil {
		names := make(map[string][]int64)
		for _, ids := range lib.editions {
			for _, id := range ids {
				book := s.books[id]
				if name := strings.TrimSpace(book.DisplayName); name != "" && opdsMedia[book.Format] != "" {
					list := names[name]
					if len(list) == 0 || workPath(s.books[list[len(list)-1]]) != workPath(book) {
						names[name] = append(list, id)
					}
				}
			}
		}
		lib.groups[kind] = names
	}
	return lib.groups[kind]
}

func sortGroupSummaries(items []groupSummary) {
	compare := groupNameOrder()
	slices.SortFunc(items, func(a, b groupSummary) int {
		return cmp.Or(compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
}

// Aggregate the existing per-work browse index once per kind and scan.
func (s *Server) groupSummaries(kind string) []groupSummary {
	if items, ok := s.adminGroups[kind]; ok {
		return items
	}
	counts := make(map[string]int)
	for _, lib := range s.home {
		for name, ids := range s.metadataGroup(lib, kind) {
			counts[name] += len(ids)
		}
	}
	items := make([]groupSummary, 0, len(counts))
	for name, count := range counts {
		items = append(items, groupSummary{Name: name, Count: count})
	}
	sortGroupSummaries(items)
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
	if !metadataKind(kind) {
		fail(w, 400, "无效的书目分类")
		return
	}
	if kind == "titles" && p.Has("source") {
		var ids []int64
		for _, lib := range s.home {
			ids = append(ids, s.metadataGroup(lib, kind)[p.Get("source")]...)
		}
		libraries := make(map[int64]string, len(s.state.Libraries))
		for _, lib := range s.state.Libraries {
			libraries[lib.ID] = lib.Name
		}
		compare := groupNameOrder()
		slices.SortFunc(ids, func(a, b int64) int {
			x, y := s.books[a], s.books[b]
			if n := compare(libraries[x.Library], libraries[y.Library]); n != 0 {
				return n
			}
			return cmp.Or(compare(x.Path, y.Path), cmp.Compare(a, b))
		})
		page, pages, start, end := adminPage(p.Get("page"), len(ids), s.state.displaySettings().LibraryGroups)
		works := make([]shelfBook, 0, end-start)
		for _, id := range ids[start:end] {
			works = append(works, compactBook(s.books[id]))
		}
		reply(w, map[string]any{"items": works, "page": page, "pages": pages, "total": len(ids)})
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
	page, pages, start, end := adminPage(p.Get("page"), len(items), s.state.displaySettings().LibraryGroups)
	reply(w, map[string]any{"items": items[start:end], "page": page, "pages": pages, "total": len(items)})
}

func (s *Server) adminTagPage(w http.ResponseWriter, r *http.Request, session Session, query string) {
	items := []groupSummary{}
	err := readRowsContext(r.Context(), s.db, `SELECT id,name FROM tags
 WHERE reader_id=(SELECT id FROM readers WHERE public_key=?) AND instr(lower(name),?)>0`, func(rows *sql.Rows) error {
		var item groupSummary
		if err := rows.Scan(&item.ID, &item.Name); err != nil {
			return err
		}
		items = append(items, item)
		return nil
	}, session.readerID, query)
	if err != nil {
		storageError(w, err)
		return
	}
	sortGroupSummaries(items)
	total := len(items)
	page, pages, start, end := adminPage(r.URL.Query().Get("page"), total, s.state.displaySettings().LibraryGroups)
	items = items[start:end]
	// Only expand associations for this page, in the same order as the sorted names.
	ids := make([]int64, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		storageError(w, err)
		return
	}
	last := -1
	var seen map[int64]bool
	err = readRowsContext(r.Context(), s.db, `WITH page AS MATERIALIZED (
 SELECT t.key AS position,t.value AS id,
 (SELECT count(*) FROM audio_tags x JOIN audio_tracks a ON a.id=x.track_id WHERE x.tag_id=t.value AND a.active=1) AS tracks
 FROM json_each(?) t)
 SELECT p.position,bt.book_id,p.tracks FROM page p LEFT JOIN book_tags bt ON bt.tag_id=p.id ORDER BY p.position`, func(rows *sql.Rows) error {
		var index, tracks int
		var id sql.NullInt64
		if err := rows.Scan(&index, &id, &tracks); err != nil {
			return err
		}
		if index != last {
			last = index
			items[index].Count = tracks
			seen = map[int64]bool{}
		}
		if book, ok := s.books[id.Int64]; id.Valid && ok {
			work := s.home[book.Library].editions[workPath(book)][0]
			if !seen[work] {
				seen[work] = true
				items[index].Count++
			}
		}
		return nil
	}, string(raw))
	if err != nil {
		storageError(w, err)
		return
	}
	reply(w, map[string]any{"items": items, "page": page, "pages": pages, "total": total})
}

type groupUpdate struct {
	before  Book
	book    Book
	sources []string
}

func (s *Server) renameGroup(w http.ResponseWriter, r *http.Request, actor string) {
	var in struct {
		Kind, Old, Name string
		BookID          int64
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
	if in.Kind == "titles" && (deleting || in.Merge || in.Names != nil) {
		fail(w, 400, "书籍显示名称不支持合并或删除")
		return
	}
	if !metadataKind(in.Kind) || in.Name == "" || utf8.RuneCountInString(in.Name) > 200 || strings.ContainsFunc(in.Name, unicode.IsControl) {
		fail(w, 400, "请填写 1 到 200 个字符的有效名称")
		return
	}
	if in.Kind == "titles" {
		b, ok := s.books[in.BookID]
		if !ok || opdsMedia[b.Format] == "" || in.Old == "" || strings.TrimSpace(b.DisplayName) != in.Old {
			fail(w, 409, "书籍或显示名称已变化，请刷新后重试")
			return
		}
		if in.Name == in.Old {
			reply(w, true)
			return
		}
		s.applyGroups(w, r, groupChange{Kind: in.Kind, Names: map[string]string{in.Old: in.Name}, Actor: actor, BookID: in.BookID})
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
	s.applyGroups(w, r, groupChange{Kind: in.Kind, Names: names, Actor: actor})
}

// Manual edits and reviewed suggestions share a single atomic write path.
func (s *Server) applyGroups(w http.ResponseWriter, r *http.Request, change groupChange) {
	updates, publish := s.prepareGroups(&change)
	if len(updates) == 0 {
		fail(w, 404, "分类不存在，请刷新后重试")
		return
	}
	s.mu.Unlock()
	err := s.saveGroupRename(r.Context(), updates, change)
	s.mu.Lock()
	if err == errStaleChange || err == errAliasConflict {
		fail(w, 409, err.Error())
		return
	}
	if err != nil {
		storageError(w, err)
		return
	}
	publish()
	reply(w, true)
}

// Hold writeMu throughout. Prepare and publish under mu, with SQL in between.
func (s *Server) prepareGroups(change *groupChange) (map[int64]groupUpdate, func()) {
	if change.Kind == "titles" {
		return s.prepareTitles(change)
	}
	updates := map[int64]groupUpdate{}
	merged := make(map[*homeLibrary]map[string][]int64)
	for _, lib := range s.home {
		group := lib.groups[change.Kind]
		lists := map[string][][]int64{}
		for old, target := range change.Names {
			if ids := group[old]; len(ids) > 0 {
				lists[target] = append(lists[target], ids)
			}
		}
		if len(lists) == 0 {
			continue
		}
		// Several selected authors or formats can refer to the same work.
		seen := make(map[string]bool)
		merged[lib] = make(map[string][]int64)
		for target, parts := range lists {
			for _, ids := range parts {
				for _, first := range ids {
					work := workPath(s.books[first])
					if seen[work] {
						continue
					}
					seen[work] = true
					for _, id := range lib.editions[work] {
						book := s.books[id]
						if sources := book.renameMetadata(change.Kind, change.Names); len(sources) != 0 {
							updates[id] = groupUpdate{s.books[id], book, sources}
						}
					}
				}
			}
			if existing := group[target]; len(existing) > 0 {
				parts = append(parts, existing)
			}
			merged[lib][target] = parts[0]
			if len(parts) > 1 {
				merged[lib][target] = s.sortedWorks(slices.Concat(parts...))
			}
		}
		change.Count += len(seen)
	}
	return updates, func() {
		for id, update := range updates {
			s.books[id] = update.book
		}
		for lib, targets := range merged {
			group := lib.groups[change.Kind]
			for target, ids := range targets {
				group[target] = ids
			}
			for old := range change.Names {
				delete(group, old)
			}
		}
		delete(s.adminGroups, change.Kind)
	}
}

// Manual edits target one work. AI review applies each source independently.
func (s *Server) prepareTitles(change *groupChange) (map[int64]groupUpdate, func()) {
	updates := map[int64]groupUpdate{}
	books := map[int64]Book{}
	apply := func(first int64) {
		b := s.books[first]
		change.Count++
		for _, id := range s.home[b.Library].editions[workPath(b)] {
			book := s.books[id]
			if sources := book.renameMetadata("titles", change.Names); len(sources) != 0 {
				updates[id] = groupUpdate{s.books[id], book, sources}
				books[id] = book
			}
		}
	}
	if change.BookID != 0 {
		apply(change.BookID)
	} else {
		for _, lib := range s.home {
			group := s.metadataGroup(lib, "titles")
			for name := range change.Names {
				for _, id := range group[name] {
					apply(id)
				}
			}
		}
	}
	return updates, func() { s.publishMetadata(map[string]bool{"titles": true}, books) }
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
	case "titles":
		b.setDefaultName()
		if opdsMedia[b.Format] != "" {
			if name := lookup(b.DisplayName); name != "" {
				b.DisplayName = name
			}
		}
	case "publishers":
		if name := lookup(b.Publisher); name != "" {
			b.Publisher = name
		}
	case "series":
		if !b.supportsSeries() {
			return nil
		}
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

func (s *Server) saveGroupRename(ctx context.Context, updates map[int64]groupUpdate, change groupChange) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := writeGroupRename(ctx, tx, updates, change); err != nil {
		return err
	}
	return tx.Commit()
}

func writeGroupRename(ctx context.Context, tx *sql.Tx, updates map[int64]groupUpdate, change groupChange) error {
	kind := change.Kind
	changeID, err := change.record(ctx, tx)
	if err != nil {
		return err
	}
	snapshot, err := tx.PrepareContext(ctx, `INSERT INTO metadata_change_items(change_id,book_id,before_value,after_value,mappings)
 SELECT ?,?,?,?,json_group_object(original,name) FROM book_renames WHERE book_id=? AND kind=?`)
	if err != nil {
		return err
	}
	defer snapshot.Close()
	save, err := tx.PrepareContext(ctx, `UPDATE books SET metadata=?,search_text=?,title=? WHERE id=?`)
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
		if _, err := snapshot.ExecContext(ctx, changeID, id, fieldValue(update.before, kind), fieldValue(update.book, kind), id, kind); err != nil {
			return err
		}
		for _, old := range update.sources {
			name := change.Names[old]
			if kind == "authors" && slices.ContainsFunc(update.before.Authors, func(a string) bool { return strings.TrimSpace(a) == name }) {
				if _, err := remember.ExecContext(ctx, id, kind, name); err != nil {
					return err
				}
			}
		}
		for _, old := range update.sources {
			name := change.Names[old]
			if _, err := remember.ExecContext(ctx, id, kind, old); err != nil {
				return err
			}
			if _, err := rename.ExecContext(ctx, name, id, kind, old); err != nil {
				return err
			}
		}
		if _, err := save.ExecContext(ctx, metadata, terms, strings.ToLower(update.book.displayTitle()), id); err != nil {
			return err
		}
	}
	return nil
}

// Reapply only corrections to the same file and source value, never to new books.
func applyBookRenames(ctx context.Context, tx *sql.Tx, books map[string]Book, libraryID int64) error {
	query := `SELECT b.public_key,r.kind,r.original,r.name FROM books b JOIN book_renames r ON b.id=r.book_id`
	var args []any
	if libraryID != 0 {
		query += " WHERE b.library_id=?"
		args = append(args, libraryID)
	}
	rows, err := tx.QueryContext(ctx, query+" ORDER BY b.id,r.kind", args...)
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
