package server

// 本文件负责书目索引、可见书库筛选、目录响应和全文搜索。
import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (book *Book) setDefaultName() bool {
	if book.DisplayName != "" || opdsMedia[book.Format] == "" || book.Path == "" {
		return false
	}
	book.DisplayName = path.Base(workPath(*book))
	return true
}

func (book Book) displayTitle() string {
	if book.DisplayName != "" {
		return book.DisplayName
	}
	return book.Title
}

func (book Book) indexMetadata() (string, error) {
	metadata, err := json.Marshal(struct {
		Metadata
		DisplayName, Path, Format string
		Added                     time.Time
		Pages                     int
	}{book.Metadata, book.DisplayName, book.Path, book.Format, book.Added, book.Pages})
	return string(metadata), err
}

func (book Book) indexFields() (string, string, error) {
	metadata, err := book.indexMetadata()
	terms := []string{book.Title, book.Path, book.Publisher, book.Series, book.Format, book.Description, book.Language, book.Identifier, book.Date, book.Device, book.Region}
	if book.DisplayName != "" && book.DisplayName != book.Title && !strings.Contains(book.Path, book.DisplayName) {
		terms = append(terms, book.DisplayName)
	}
	terms = append(terms, book.Authors...)
	terms = append(terms, book.Subjects...)
	return metadata, strings.ToLower(strings.Join(terms, "\n")), err
}

// 管理员可看全部书籍，普通读者仅能看获授权书库中的书籍。
const visibleBooks = " FROM books b WHERE " + bookAccess
const bookAccess = `b.active=1 AND b.library_id IS NOT NULL AND (? OR EXISTS
 (SELECT 1 FROM grants g JOIN users u ON u.id=g.reader_id
  WHERE g.reader_id=(SELECT id FROM readers WHERE public_key=?) AND g.library_id=b.library_id AND u.disabled=0))`
const selectBooks = `SELECT b.id,b.library_id,b.metadata,(SELECT COUNT(DISTINCT l.reader_id) FROM favorites f JOIN lists l ON l.id=f.list_id WHERE f.book_id=b.id) AS favorite_count`

func (s *Server) readBooks(ctx context.Context, query string, visit func(Book), args ...any) error {
	return readRowsContext(ctx, s.db, query, func(rows *sql.Rows) error {
		var meta sql.RawBytes
		var count int
		var id, libraryID int64
		var book Book
		if err := rows.Scan(&id, &libraryID, &meta, &count); err != nil {
			return err
		}
		if err := json.Unmarshal(meta, &book); err != nil {
			return err
		}
		book.ID, book.Library, book.FavoriteCount = id, libraryID, count
		visit(book)
		return nil
	}, args...)
}

func (s *Server) listBooks(ctx context.Context, query string, args ...any) ([]Book, error) {
	books := []Book{}
	err := s.readBooks(ctx, query, func(book Book) {
		books = append(books, book)
	}, args...)
	return books, err
}

// restoreBookIndex 从 SQLite 恢复已扫描的书籍，启动时无需访问书库文件。
func (s *Server) restoreBookIndex() error {
	started := time.Now()
	roots := make(map[int64]string, len(s.state.Libraries))
	for _, library := range s.state.Libraries {
		roots[library.ID] = library.Directory
	}
	s.books = make(map[int64]Book)
	s.directories = make(map[int64][]string)
	if err := readRows(s.db, "SELECT library_id,paths FROM library_directories", func(rows *sql.Rows) error {
		var id int64
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		var dirs []string
		if err := json.Unmarshal(data, &dirs); err != nil {
			return err
		}
		s.directories[id] = dirs
		return nil
	}); err != nil {
		return err
	}
	// Older databases have no directory snapshot until the first successful scan.
	seen := make(map[int64]map[string]bool)
	for id := range roots {
		if _, ok := s.directories[id]; !ok {
			seen[id] = make(map[string]bool)
		}
	}
	addParents := func(id int64, dir string) {
		dirs := seen[id]
		for dir != "." && dir != "/" && dir != "" && !dirs[dir] {
			dirs[dir] = true
			s.directories[id] = append(s.directories[id], dir)
			dir = path.Dir(dir)
		}
	}
	for id := range seen {
		if err := readRows(s.db, "SELECT DISTINCT folder FROM audio_tracks WHERE library_id=? AND active=1 AND kind='music'", func(rows *sql.Rows) error {
			var folder string
			if err := rows.Scan(&folder); err != nil {
				return err
			}
			addParents(id, folder)
			return nil
		}, id); err != nil {
			return err
		}
	}
	var legacy, legacySeries []int64
	// Read in rowid order to avoid random table lookups through the title index.
	const query = `SELECT id,library_id,CAST(metadata AS BLOB),0 FROM books
		WHERE active=1 AND library_id IS NOT NULL ORDER BY id`
	err := s.readBooks(context.Background(), query, func(book Book) {
		if book.setDefaultName() && book.DisplayName != book.Title {
			legacy = append(legacy, book.ID)
		}
		if book.Series != "" && !book.supportsSeries() {
			book.Series = ""
			legacySeries = append(legacySeries, book.ID)
		}
		book.root = roots[book.Library]
		s.books[book.ID] = book
		if seen[book.Library] != nil {
			addParents(book.Library, path.Dir(book.Path))
		}
	})
	if err != nil {
		return err
	}
	for id := range seen {
		slices.Sort(s.directories[id])
	}
	logStartupStage("read_books", started, "indexed_books", len(s.books), "legacy_names", len(legacy), "legacy_series", len(legacySeries))
	started = time.Now()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Older indexes sorted by embedded metadata. The original path is already searchable.
	if len(legacy) > 0 {
		stmt, err := tx.Prepare(`UPDATE books SET title=?,metadata=json_set(metadata,'$.DisplayName',?) WHERE id=?`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, id := range legacy {
			name := s.books[id].DisplayName
			if _, err := stmt.Exec(strings.ToLower(name), name, id); err != nil {
				return err
			}
		}
	}
	// Repair only old index entries that included non-book series in search results.
	if len(legacySeries) > 0 {
		stmt, err := tx.Prepare(`UPDATE books SET metadata=?,search_text=? WHERE id=?`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, id := range legacySeries {
			data, terms, err := s.books[id].indexFields()
			if err != nil {
				return err
			}
			if _, err := stmt.Exec(data, terms, id); err != nil {
				return err
			}
		}
	}
	if err := cleanMetadata(tx, s.books); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	logStartupStage("metadata", started)
	started = time.Now()
	s.rebuildHome(0)
	logStartupStage("group_index", started)
	return nil
}

func (task BackgroundTask) active() bool {
	return task.Status == "queued" || task.Status == "running" || task.Status == "canceling" || task.Status == "committing"
}

func (s *Server) activeScans() []int64 {
	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	ids := []int64{}
	for _, task := range s.tasks {
		if task.active() {
			ids = append(ids, task.LibraryID)
		}
	}
	return ids
}

func (s *Server) scanInProgress() bool {
	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	for _, task := range s.tasks {
		if task.active() {
			return true
		}
	}
	return false
}

// shelfBook contains the fields used for grouping, cards, navigation and the reader.
type shelfBook struct {
	ID, Library                            int64
	DisplayName                            string `json:",omitempty"`
	Title, Path, Format, Publisher, Series string
	Authors                                []string
	Added                                  time.Time
}

func (s *Server) catalog(w http.ResponseWriter, r *http.Request, session Session) {
	scanning := s.scanInProgress()
	params := r.URL.Query()
	view := params.Get("view")
	paged := view == "authors" || view == "publishers" || view == "series" || view == "library"
	light := view == "meta" || view == "read" || view == "search" || view == "video" || view == "images" || view == "favorites" || view == "tags" || paged
	compact := view == "shelf" || view == "home" || light
	if compact {
		logFields(w, slog.String("view", view))
	} else {
		logFields(w, slog.String("view", "full"))
	}
	reader := ReaderData{Lists: map[string][]int64{}, FavoriteDates: map[string]map[int64]*time.Time{}}
	var err error
	tags := []tag{}
	if view == "home" {
		reader.Reading, err = s.recentReading(r.Context(), session)
	} else if !light {
		reader, err = s.visibleReaderData(session)
	} else if view == "favorites" {
		reader, err = s.visibleLists(session)
	}
	if err == nil && view == "tags" {
		tags, err = s.tagsFor(session, []shelfBook{})
	} else if err == nil && !light && view != "home" {
		tags, err = s.visibleTags(session)
	}
	if err != nil {
		storageError(w, err)
		return
	}
	visible := make(map[int64]bool)
	for _, library := range s.state.Libraries {
		visible[library.ID] = s.canAccessLibrary(session, library.ID)
	}
	var count int
	var page browsePage
	var books any
	extra := map[string]any{}
	if view == "home" || light {
		items := []shelfBook{}
		switch {
		case view == "library":
			items, page, err = s.libraryPage(r.Context(), params, visible)
			if err != nil {
				storageError(w, err)
				return
			}
		case paged:
			items, page = s.browse(params, visible)
		case view == "video" || view == "images":
			if len(params.Get("q")) > 1024 {
				fail(w, 400, "搜索关键词过长")
				return
			}
			var more bool
			items, more, err = s.mediaPage(r, session, extra)
			if err != nil {
				if r.Context().Err() == nil {
					storageError(w, err)
				}
				return
			}
			extra["more"] = more
		case view == "read":
			id, _ := strconv.ParseInt(params.Get("name"), 10, 64)
			if b, ok := s.accessibleBook(session, id); ok {
				items = append(items, compactBook(b))
			}
		case view == "search":
			formats := []string{}
			seen := map[string]bool{}
			for id, lib := range s.home {
				if visible[id] {
					for f := range lib.formats {
						if !seen[f] {
							formats = append(formats, f)
							seen[f] = true
						}
					}
				}
			}
			slices.Sort(formats)
			extra["formats"] = formats
		case view == "favorites":
			counts, e := s.favoriteTrackCounts(r.Context(), session)
			if e != nil {
				storageError(w, e)
				return
			}
			pages := map[string]personalPage{}
			ids := []int64{}
			for name, list := range reader.Lists {
				p, e := s.personalPage(r.Context(), session, list, params.Get("list:"+name), name, 0, counts[name])
				if e != nil {
					storageError(w, e)
					return
				}
				pages[name] = p
				ids = append(ids, p.IDs...)
			}
			extra["favoritePages"] = pages
			items = s.expandEditions(ids)
		case view == "tags":
			selected, _ := strconv.ParseInt(params.Get("name"), 10, 64)
			if len(tags) > 0 {
				current := tags[0]
				for _, t := range tags {
					if t.ID == selected {
						current = t
						break
					}
				}
				err = readRows(s.db, `SELECT book_id FROM book_tags WHERE tag_id=?`, func(rows *sql.Rows) error {
					var id int64
					if e := rows.Scan(&id); e != nil {
						return e
					}
					if _, ok := s.accessibleBook(session, id); ok {
						current.Books = append(current.Books, id)
					}
					return nil
				}, current.ID)
				if err != nil {
					storageError(w, err)
					return
				}
				p, e := s.personalPage(r.Context(), session, current.Books, params.Get("page"), "", current.ID, 0)
				if e != nil {
					storageError(w, e)
					return
				}
				extra["tagPage"] = p
				extra["tagID"] = current.ID
				items = s.expandEditions(p.IDs)
			}
		case view == "home":
			items, count = s.homeBooks(visible, reader.Reading)
		}
		books = items
		if view != "meta" && view != "search" {
			if view != "favorites" {
				data, e := s.listsFor(session, items)
				if e != nil {
					storageError(w, e)
					return
				}
				reader.Lists, reader.FavoriteDates = data.Lists, data.FavoriteDates
			}
			tags, err = s.tagsFor(session, items)
			if err != nil {
				storageError(w, err)
				return
			}
			limitAssociations(reader, tags, items)
		}
		if light || view == "home" {
			reader.Reading, err = s.readingFor(session, items)
			if err != nil {
				storageError(w, err)
				return
			}
		}
	} else if compact {
		items := []shelfBook{}
		for _, book := range s.books {
			if visible[book.Library] {
				items = append(items, compactBook(book))
			}
		}
		books = items
	} else {
		items, err := s.listBooks(r.Context(), selectBooks+visibleBooks, session.Admin, session.readerID)
		if err != nil {
			storageError(w, err)
			return
		}
		for i := range items {
			items[i].setDefaultName()
		}
		books = items
	}
	libraries := []Library{}
	directories := make(map[int64][]string)
	for _, library := range s.state.Libraries {
		if !visible[library.ID] {
			continue
		}
		if !session.Admin {
			library.Directory = ""
		}
		libraries = append(libraries, library)
		if !compact || view == "library" && strconv.FormatInt(library.ID, 10) == params.Get("library") {
			directories[library.ID] = s.directories[library.ID]
		}
	}
	result := map[string]any{"libraries": libraries, "books": books, "directories": directories,
		"reading": reader.Reading, "lists": reader.Lists, "favoriteDates": reader.FavoriteDates, "scanning": scanning,
		"booksPerPage": s.state.pageSize(), "pageSizes": s.state.displaySettings(), "tags": tags}
	if view == "meta" && session.Admin {
		counts := make(map[int64]int, len(libraries))
		videos := make(map[int64]int, len(libraries))
		images := make(map[int64]int, len(libraries))
		for _, lib := range libraries {
			if index := s.home[lib.ID]; index != nil {
				counts[lib.ID] = index.bookCount
				videos[lib.ID] = index.videoCount
				images[lib.ID] = index.imageCount
			}
		}
		result["libraryCounts"] = counts
		result["videoCounts"] = videos
		result["imageCounts"] = images
		result["scanningLibraries"] = s.activeScans()
	}
	if view == "meta" && session.Admin && params.Has("audioCounts") {
		audioCounts := map[int64]int{}
		if err := readRowsContext(r.Context(), s.db, `SELECT library_id, count(*) FROM audio_tracks WHERE active=1 GROUP BY library_id`, func(rows *sql.Rows) error {
			var id int64
			var n int
			if err := rows.Scan(&id, &n); err != nil {
				return err
			}
			audioCounts[id] = n
			return nil
		}); err != nil {
			storageError(w, err)
			return
		}
		result["audioCounts"] = audioCounts
	}
	if view == "home" {
		result["workCount"] = count
	}
	if paged {
		result["browse"] = page
	}
	for key, value := range extra {
		result[key] = value
	}
	logFields(w, slog.Int("libraries", len(libraries)), slog.Bool("scanning", scanning))
	reply(w, result)
}

func (s *Server) mediaPage(r *http.Request, session Session, extra map[string]any) ([]shelfBook, bool, error) {
	size := s.state.displaySettings().Video
	params := r.URL.Query()
	page, _ := strconv.ParseInt(params.Get("page"), 10, 32)
	query := visibleBooks
	args := []any{session.Admin, session.readerID}
	order := "b.title,b.id"
	images := params.Get("view") == "images"
	tab := params.Get("tab")
	if !images && tab == "recent" {
		query = ` FROM reading v JOIN books b ON b.id=v.book_id WHERE ` + bookAccess +
			` AND v.reader_id=(SELECT id FROM readers WHERE public_key=?) AND v.position>0 AND coalesce(v.progress,0)<100`
		order = "v.opened_ms DESC,b.id"
		args = append(args, session.readerID)
	}
	if images {
		query += " AND b.format IN " + imageSQL
	} else {
		query += " AND b.format IN " + videoSQL
	}
	if library := params.Get("library"); library != "" {
		query += " AND b.library_id=?"
		args = append(args, library)
	}
	if format := params.Get("format"); format != "" {
		query += " AND b.format=?"
		args = append(args, format)
	}
	if term := strings.TrimSpace(params.Get("q")); term != "" {
		query += " AND instr(b.search_text,?)>0"
		args = append(args, strings.ToLower(term))
	}
	offset := max(0, page-1) * int64(size)
	if tab == "folder" || images && (tab == "time" || tab == "region" || tab == "device") {
		return s.groupedMedia(r, session, "SELECT b.id"+query+" ORDER BY "+order, args, offset, size, extra)
	}
	var total int64
	if err := s.db.QueryRowContext(r.Context(), "SELECT count(*)"+query, args...).Scan(&total); err != nil {
		return nil, false, err
	}
	extra["mediaTotal"] = total
	items := make([]shelfBook, 0, size)
	err := readRowsContext(r.Context(), s.db, "SELECT b.id"+query+" ORDER BY "+order+" LIMIT ? OFFSET ?", func(rows *sql.Rows) error {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if book, ok := s.accessibleBook(session, id); ok {
			items = append(items, compactBook(book))
		}
		return nil
	}, append(args, size, offset)...)
	return items, offset+int64(size) < total, err
}

func limitAssociations(reader ReaderData, tags []tag, items []shelfBook) {
	shown := make(map[int64]bool, len(items))
	for _, item := range items {
		shown[item.ID] = true
	}
	hidden := func(id int64) bool { return !shown[id] }
	for name, ids := range reader.Lists {
		reader.Lists[name] = slices.DeleteFunc(ids, hidden)
		for id := range reader.FavoriteDates[name] {
			if hidden(id) {
				delete(reader.FavoriteDates[name], id)
			}
		}
	}
	for i := range tags {
		tags[i].Books = slices.DeleteFunc(tags[i].Books, hidden)
	}
}

func adminPage(requested string, n, size int) (page, pages, start, end int) {
	pages = max(1, (n+size-1)/size)
	page, _ = strconv.Atoi(requested)
	page = min(pages, max(1, page))
	start = (page - 1) * size
	return page, pages, start, min(n, start+size)
}

func (s *Server) backgroundTasks(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	s.taskMu.Lock()
	if !params.Has("page") {
		tasks := append([]BackgroundTask{}, s.tasks...)
		s.taskMu.Unlock()
		reply(w, tasks)
		return
	}
	n := len(s.tasks)
	size := s.state.displaySettings().Tasks
	page, pages, start, end := adminPage(params.Get("page"), n, size)
	revision := strconv.Itoa(page) + ":" + strconv.FormatUint(s.taskRevision, 10)
	result := map[string]any{"page": page, "pages": pages, "revision": revision, "completed": s.completedScans}
	if params.Get("revision") != revision {
		items := append([]BackgroundTask{}, s.tasks[n-end:n-start]...)
		slices.Reverse(items)
		result["items"] = items
	}
	s.taskMu.Unlock()
	reply(w, result)
}

func (s *Server) searchBooks(w http.ResponseWriter, r *http.Request, session Session) {
	params := r.URL.Query()
	words := strings.Fields(strings.ToLower(params.Get("q")))
	if len(params.Get("q")) > 1024 || len(words) > 24 {
		fail(w, 400, "搜索关键词过长")
		return
	}
	query := selectBooks + visibleBooks
	args := []any{session.Admin, session.readerID}
	for _, word := range words {
		query += ` AND instr(b.search_text, ?) > 0`
		args = append(args, word)
	}
	if library := params.Get("library"); library != "" {
		query += ` AND b.library_id=?`
		args = append(args, library)
	}
	if format := params.Get("format"); format != "" {
		query += ` AND b.format=?`
		args = append(args, format)
	}
	if params.Get("sort") == "favorites" {
		query += ` ORDER BY favorite_count DESC, b.title, b.public_key`
	} else {
		query += ` ORDER BY b.title,b.public_key`
	}
	offset, err := strconv.Atoi(params.Get("offset"))
	if params.Get("offset") != "" && (err != nil || offset < 0) {
		fail(w, 400, "搜索页码无效")
		return
	}
	pageSize := s.state.displaySettings().Search
	books, err := s.listBooks(r.Context(), query+` LIMIT ? OFFSET ?`, append(args, pageSize+1, offset)...)
	if err != nil {
		if r.Context().Err() == nil {
			storageError(w, err)
		}
		return
	}
	more := len(books) > pageSize
	if more {
		books = books[:pageSize]
	}
	ids := make([]int64, len(books))
	for i, b := range books {
		books[i].setDefaultName()
		ids[i] = b.ID
	}
	editions := s.expandEditions(ids)
	logFields(w, slog.Int("offset", offset), slog.Int("results", len(books)), slog.Bool("more", more))
	reader, err := s.listsFor(session, editions)
	if err != nil {
		storageError(w, err)
		return
	}
	tags, err := s.tagsFor(session, editions)
	if err != nil {
		storageError(w, err)
		return
	}
	reply(w, map[string]any{"books": books, "more": more, "editions": editions, "lists": reader.Lists, "tags": tags})
}
