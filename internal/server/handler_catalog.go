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

// indexBooks 在一个事务内更新扫描结果，并保留离线书籍的历史记录。
func (s *Server) indexBooks(books map[string]Book) error {
	return s.indexBookSet(books, 0, nil)
}

// indexBookSet 按范围更新扫描结果，libraryID 为零时更新全部书库。
func (s *Server) indexBookSet(books map[string]Book, libraryID int64, audio map[int64]*audioScan) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if libraryID == 0 {
		_, err = tx.Exec(`UPDATE books SET active=0 WHERE active=1`)
	} else {
		_, err = tx.Exec(`UPDATE books SET active=0 WHERE active=1 AND library_id=?`, libraryID)
	}
	if err != nil {
		return err
	}
	if err := applyBookRenames(tx, books, libraryID); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO books (public_key,library_id,metadata,search_text,title,format,active)
 VALUES (?,?,?,?,?,?,1)
 ON CONFLICT(public_key) DO UPDATE SET library_id=excluded.library_id,metadata=excluded.metadata,search_text=excluded.search_text,
 title=excluded.title,format=excluded.format,active=1 RETURNING id`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for key, book := range books {
		metadata, terms, err := book.indexFields()
		if err != nil {
			return err
		}
		if err = stmt.QueryRow(key, book.Library, metadata, terms, strings.ToLower(book.Title), book.Format).Scan(&book.ID); err != nil {
			return err
		}
		books[key] = book
	}
	if err := cleanMetadata(tx, books); err != nil {
		return err
	}
	for id, scan := range audio {
		if err := scan.commit(tx, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (book Book) indexFields() (string, string, error) {
	metadata, err := json.Marshal(struct {
		Metadata
		Path, Format string
		Added        time.Time
		Pages        int
	}{book.Metadata, book.Path, book.Format, book.Added, book.Pages})
	terms := []string{book.Title, book.Path, book.Publisher, book.Series, book.Format, book.Description, book.Language, book.Identifier, book.Date}
	terms = append(terms, book.Authors...)
	terms = append(terms, book.Subjects...)
	return string(metadata), strings.ToLower(strings.Join(terms, "\n")), err
}

// 管理员可看全部书籍，普通读者仅能看获授权书库中的书籍。
const visibleBooks = " FROM books b WHERE " + bookAccess
const bookAccess = `b.active=1 AND b.library_id IS NOT NULL AND (? OR EXISTS
 (SELECT 1 FROM grants g JOIN users u ON u.id=g.reader_id
  WHERE g.reader_id=(SELECT id FROM readers WHERE public_key=?) AND g.library_id=b.library_id AND u.disabled=0))`
const selectBooks = `SELECT b.id,b.library_id,b.metadata,(SELECT COUNT(DISTINCT l.reader_id) FROM favorites f JOIN lists l ON l.id=f.list_id WHERE f.book_id=b.id) AS favorite_count`

func (s *Server) listBooks(ctx context.Context, query string, args ...any) ([]Book, error) {
	books := []Book{}
	err := readRowsContext(ctx, s.db, query, func(rows *sql.Rows) error {
		var meta string
		var count int
		var id, libraryID int64
		var book Book
		if err := rows.Scan(&id, &libraryID, &meta, &count); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(meta), &book); err != nil {
			return err
		}
		book.ID, book.Library, book.FavoriteCount = id, libraryID, count
		books = append(books, book)
		return nil
	}, args...)
	return books, err
}

// restoreBookIndex 从 SQLite 恢复已扫描的书籍，启动时无需访问书库文件。
func (s *Server) restoreBookIndex() error {
	books, err := s.listBooks(context.Background(), `SELECT id,library_id,metadata,0 FROM books WHERE active=1 AND library_id IS NOT NULL`)
	if err != nil {
		return err
	}
	roots := make(map[int64]string, len(s.state.Libraries))
	for _, library := range s.state.Libraries {
		roots[library.ID] = library.Directory
	}
	s.books = make(map[int64]Book, len(books))
	s.directories = make(map[int64][]string)
	seen := make(map[int64]map[string]bool)
	for _, book := range books {
		book.root = roots[book.Library]
		s.books[book.ID] = book
		if seen[book.Library] == nil {
			seen[book.Library] = make(map[string]bool)
		}
		dirs := seen[book.Library]
		for dir := path.Dir(book.Path); dir != "." && dir != "/" && !dirs[dir]; dir = path.Dir(dir) {
			dirs[dir] = true
			s.directories[book.Library] = append(s.directories[book.Library], dir)
		}
	}
	for _, dirs := range s.directories {
		slices.Sort(dirs)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := cleanMetadata(tx, s.books); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.rebuildHome(0)
	return nil
}

func (s *Server) scanInProgress() bool {
	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	for _, task := range s.tasks {
		if task.Status == "queued" || task.Status == "running" {
			return true
		}
	}
	return false
}

// shelfBook contains the fields used for grouping, cards, navigation and the reader.
type shelfBook struct {
	ID, Library                            int64
	Title, Path, Format, Publisher, Series string
	Authors                                []string
	Added                                  time.Time
}

func (s *Server) catalog(w http.ResponseWriter, r *http.Request, session Session) {
	scanning := s.scanInProgress()
	params := r.URL.Query()
	view := params.Get("view")
	paged := view == "authors" || view == "publishers" || view == "series" || view == "library"
	light := view == "meta" || view == "read" || view == "search" || view == "video" || view == "favorites" || view == "tags" || paged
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
		case paged:
			items, page = s.browse(params, visible)
		case view == "video":
			if len(params.Get("q")) > 1024 {
				fail(w, 400, "搜索关键词过长")
				return
			}
			var more bool
			items, more, err = s.videoPage(r, session)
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
			pages := map[string]personalPage{}
			ids := []int64{}
			for name, list := range reader.Lists {
				p := s.personalBooks(list, params.Get("list:"+name))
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
				p := s.personalBooks(current.Books, params.Get("page"))
				extra["tagPage"] = p
				extra["tagID"] = current.ID
				items = s.expandEditions(p.IDs)
			}
		case view == "home":
			items, count = s.homeBooks(visible, reader.Reading)
		}
		books = items
		if view != "meta" && view != "read" && view != "search" && view != "video" {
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
		"booksPerPage": s.state.pageSize(), "tags": tags}
	if view == "meta" && session.Admin {
		counts := make(map[int64]int, len(libraries))
		for _, lib := range libraries {
			if index := s.home[lib.ID]; index != nil {
				counts[lib.ID] = len(index.editions)
			}
		}
		result["libraryCounts"] = counts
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

func (s *Server) videoPage(r *http.Request, session Session) ([]shelfBook, bool, error) {
	const size = 24
	params := r.URL.Query()
	page, _ := strconv.ParseInt(params.Get("page"), 10, 32)
	query := "SELECT b.id" + visibleBooks
	args := []any{session.Admin, session.readerID}
	order := "b.title,b.id"
	if params.Get("tab") == "recent" {
		query = `SELECT b.id FROM reading v JOIN books b ON b.id=v.book_id WHERE ` + bookAccess +
			` AND v.reader_id=(SELECT id FROM readers WHERE public_key=?) AND v.position>0 AND coalesce(v.progress,0)<100`
		order = "v.opened_ms DESC,b.id"
		args = append(args, session.readerID)
	}
	query += " AND b.format IN ('mp4','webm')"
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
	items := make([]shelfBook, 0, size+1)
	err := readRowsContext(r.Context(), s.db, query+" ORDER BY "+order+" LIMIT ? OFFSET ?", func(rows *sql.Rows) error {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if book, ok := s.accessibleBook(session, id); ok {
			items = append(items, compactBook(book))
		}
		return nil
	}, append(args, size+1, max(0, page-1)*size)...)
	return items[:min(size, len(items))], len(items) > size, err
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

func adminPage(requested string, n int) (page, pages, start, end int) {
	const size = 25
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
	page, pages, start, end := adminPage(params.Get("page"), n)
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
	const pageSize = 48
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
