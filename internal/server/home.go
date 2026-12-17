package server

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"time"
)

func compactBook(b Book) shelfBook {
	return shelfBook{ID: b.ID, Library: b.Library, Title: b.Title, DisplayName: b.DisplayName, Path: b.Path,
		Format: b.Format, Publisher: b.Publisher, Series: b.Series, Authors: b.Authors, Added: b.Added}
}

type homeLibrary struct {
	bookCount, videoCount, imageCount int
	formats                           map[string]bool
	groups                            map[string]map[string][]int64
	editions                          map[string][]int64
	added                             []homeEntry
}

type homeEntry struct {
	library int64
	work    string
	date    time.Time
	title   string
}

func workPath(b Book) string {
	return strings.TrimSuffix(b.Path, path.Ext(b.Path))
}

func entry(b Book, date time.Time) homeEntry {
	return homeEntry{b.Library, workPath(b), date, b.Title}
}

// Keep enough entries per library for a later increase without a rescan.
func topWorks(top []homeEntry, item homeEntry, limit int) []homeEntry {
	if len(top) == limit && item.date.Before(top[limit-1].date) {
		return top
	}
	i := 0
	for i < len(top) {
		other := top[i]
		if cmp.Or(other.date.Compare(item.date), cmp.Compare(item.title, other.title),
			cmp.Compare(item.work, other.work), cmp.Compare(item.library, other.library)) < 0 {
			break
		}
		if item.library == other.library && item.work == other.work {
			return top
		}
		i++
	}
	if i == limit {
		return top
	}
	for j := i; j < len(top); j++ {
		if top[j].library == item.library && top[j].work == item.work {
			top = slices.Delete(top, j, j+1)
			break
		}
	}
	top = slices.Insert(top, i, item)
	return top[:min(limit, len(top))]
}

func (s *Server) rebuildHome(libraryID int64) {
	s.adminGroups = nil
	if libraryID == 0 || s.home == nil {
		s.home = make(map[int64]*homeLibrary)
		libraryID = 0
	} else {
		delete(s.home, libraryID)
	}
	for _, b := range s.books {
		if libraryID != 0 && b.Library != libraryID {
			continue
		}
		s.addHomeBook(b)
	}
	for id, lib := range s.home {
		if libraryID == 0 || id == libraryID {
			s.indexGroups(lib)
		}
	}
}

func (s *Server) addHomeBook(b Book) {
	lib := s.home[b.Library]
	if lib == nil {
		lib = &homeLibrary{editions: make(map[string][]int64)}
		s.home[b.Library] = lib
	}
	item := entry(b, b.Added)
	lib.editions[item.work] = append(lib.editions[item.work], b.ID)
	lib.added = topWorks(lib.added, item, maxPageSize)
}

// Read through ties at the cutoff so topWorks can apply the same title ordering.
func (s *Server) recentReading(ctx context.Context, session Session) (map[int64]Reading, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT book_id,opened_ms FROM reading WHERE reader_id=(SELECT id FROM readers WHERE public_key=?) ORDER BY opened_ms DESC`, session.readerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reading := map[int64]Reading{}
	seen := map[int64]bool{}
	limit := s.state.displaySettings().Home
	var cutoff int64
	for rows.Next() {
		var id, opened int64
		if err := rows.Scan(&id, &opened); err != nil {
			return nil, err
		}
		if len(seen) >= limit && opened < cutoff {
			break
		}
		b, ok := s.accessibleBook(session, id)
		if !ok {
			continue
		}
		key := s.home[b.Library].editions[workPath(b)][0]
		if seen[key] {
			continue
		}
		seen[key] = true
		cutoff = opened
		reading[id] = Reading{Opened: fromMillis(opened)}
	}
	return reading, rows.Err()
}

func (s *Server) homeBooks(visible map[int64]bool, reading map[int64]Reading) ([]shelfBook, int) {
	limit := s.state.displaySettings().Home
	var added, recent []homeEntry
	count := 0
	for id, lib := range s.home {
		if visible[id] {
			count += len(lib.editions)
			for _, item := range lib.added[:min(limit, len(lib.added))] {
				added = topWorks(added, item, limit)
			}
		}
	}
	for id, record := range reading {
		if b, ok := s.books[id]; ok && visible[b.Library] {
			recent = topWorks(recent, entry(b, record.Opened), limit)
		}
	}
	books := []shelfBook{}
	seen := make(map[int64]bool)
	for _, item := range append(added, recent...) {
		for _, id := range s.home[item.library].editions[item.work] {
			if !seen[id] {
				seen[id] = true
				books = append(books, compactBook(s.books[id]))
			}
		}
	}
	return books, count
}
