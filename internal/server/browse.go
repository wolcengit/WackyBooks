package server

import (
	"cmp"
	"context"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

func groupNameOrder() func(string, string) int {
	c := collate.New(language.Chinese, collate.Numeric)
	return func(a, b string) int {
		return cmp.Or(c.CompareString(a, b), strings.Compare(a, b))
	}
}

func (s *Server) titleOrder() func(int64, int64) int {
	c := collate.New(language.Chinese)
	return func(a, b int64) int {
		x, y := s.books[a], s.books[b]
		if n := c.CompareString(x.displayTitle(), y.displayTitle()); n != 0 {
			return n
		}
		return cmp.Or(strings.Compare(x.Path, y.Path), cmp.Compare(a, b))
	}
}

// Each group stores one matching edition per work. Expand formats only after paging.
func (s *Server) indexGroups(lib *homeLibrary) {
	lib.bookCount, lib.videoCount, lib.imageCount = 0, 0, 0
	lib.formats = make(map[string]bool)
	lib.groups = map[string]map[string][]int64{"authors": {}, "publishers": {}, "series": {}, "library": {}}
	// Reuse each title's collation key across groups, only while indexing this library.
	type sortKey struct{ title, path string }
	keys := make(map[int64]sortKey, len(lib.editions))
	c := collate.New(language.Chinese)
	var buf collate.Buffer
	order := func(a, b int64) int {
		x, y := keys[a], keys[b]
		return cmp.Or(strings.Compare(x.title, y.title), strings.Compare(x.path, y.path), cmp.Compare(a, b))
	}
	for work, ids := range lib.editions {
		for _, id := range ids {
			b := s.books[id]
			buf.Reset()
			keys[id] = sortKey{string(c.KeyFromString(&buf, b.displayTitle())), b.Path}
		}
		slices.SortFunc(ids, order)
		add := func(kind, name string, id int64) {
			group := lib.groups[kind]
			list := group[name]
			if len(list) > 0 && workPath(s.books[list[len(list)-1]]) == work {
				return
			}
			group[name] = append(list, id)
		}
		dir := path.Dir(s.books[ids[0]].Path)
		if dir == "." {
			dir = ""
		}
		add("library", dir, ids[0])
		series := "未知系列"
		for _, id := range ids {
			b := s.books[id]
			if name := strings.TrimSpace(b.Series); name != "" && b.supportsSeries() {
				series = name
				break
			}
		}
		hasBook := false
		for _, id := range ids {
			b := s.books[id]
			if isVideo(b.Format) {
				lib.videoCount++
			} else if imageFormats[b.Format] {
				lib.imageCount++
			} else {
				hasBook = true
			}
			lib.formats[b.Format] = true
			add("publishers", cmp.Or(strings.TrimSpace(b.Publisher), "未知出版社"), id)
			if b.supportsSeries() {
				add("series", cmp.Or(strings.TrimSpace(b.Series), series), id)
			}
			named := false
			for _, author := range b.Authors {
				if name := strings.TrimSpace(author); name != "" {
					add("authors", name, id)
					named = true
				}
			}
			if !named {
				add("authors", "未知作者", id)
			}
		}
		if hasBook {
			lib.bookCount++
		}
	}
	for _, groups := range lib.groups {
		for _, ids := range groups {
			slices.SortFunc(ids, order)
		}
	}
}

type personalPage struct {
	Tracks []savedTrack `json:"tracks,omitempty"`
	IDs    []int64      `json:"ids"`
	Page   int          `json:"page"`
	Pages  int          `json:"pages"`
}

// Sort in place, keeping the first matching edition of each work per library.
func (s *Server) sortedWorks(ids []int64) []int64 {
	slices.SortFunc(ids, s.titleOrder())
	seen := map[int64]bool{}
	works := ids[:0]
	for _, id := range ids {
		b := s.books[id]
		key := s.home[b.Library].editions[workPath(b)][0]
		if !seen[key] {
			seen[key] = true
			works = append(works, id)
		}
	}
	return works
}

// Input IDs have already passed the reader's visibility checks.
func (s *Server) pageWorks(works []int64, requested string, tracks int) (personalPage, int) {
	size := s.state.pageSize()
	pages := max(1, (len(works)+tracks-1)/size+1)
	n, _ := strconv.Atoi(requested)
	n = min(max(n, 1), pages)
	start := (n - 1) * size
	return personalPage{IDs: works[min(start, len(works)):min(start+size, len(works))], Page: n, Pages: pages}, max(0, start-len(works))
}

func (s *Server) expandEditions(ids []int64) []shelfBook {
	items := []shelfBook{}
	seen := map[int64]bool{}
	for _, id := range ids {
		b, ok := s.books[id]
		if !ok || s.home[b.Library] == nil {
			continue
		}
		for _, edition := range s.home[b.Library].editions[workPath(b)] {
			if !seen[edition] {
				items = append(items, compactBook(s.books[edition]))
				seen[edition] = true
			}
		}
	}
	return items
}

type browsePage struct {
	Tracks     []savedTrack `json:"tracks,omitempty"`
	Names      []string     `json:"names"`
	Selected   string       `json:"selected"`
	GroupPage  int          `json:"groupPage"`
	GroupPages int          `json:"groupPages"`
	Page       int          `json:"page"`
	Pages      int          `json:"pages"`
}

// Directory groups already contain one sorted ID per work. Audio-only libraries
// have no home index, so resolve visibility independently of the book list.
func (s *Server) libraryPage(ctx context.Context, params url.Values, visible map[int64]bool) ([]shelfBook, browsePage, error) {
	id, err := strconv.ParseInt(params.Get("library"), 10, 64)
	p := browsePage{Selected: params.Get("name"), Names: []string{}, Page: 1, Pages: 1}
	if err != nil || !visible[id] {
		return []shelfBook{}, p, nil
	}
	var works []int64
	if lib := s.home[id]; lib != nil {
		works = lib.groups["library"][p.Selected]
	}
	const from = " FROM audio_tracks a WHERE a.active=1 AND a.kind='music' AND a.library_id=? AND a.folder=?"
	args := []any{id, cmp.Or(p.Selected, ".")}
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*)"+from, args...).Scan(&count); err != nil {
		return nil, p, err
	}
	page, err := s.pageWithTracks(ctx, works, params.Get("page"), count, "NULL"+from, audioTrackOrder, args)
	p.Page, p.Pages, p.Tracks = page.Page, page.Pages, page.Tracks
	return s.expandEditions(page.IDs), p, err
}

func (s *Server) browse(params url.Values, visible map[int64]bool) ([]shelfBook, browsePage) {
	kind := params.Get("view")
	p := browsePage{Selected: params.Get("name"), Names: []string{}}
	groups := map[string][][]int64{}
	for id, lib := range s.home {
		if !visible[id] {
			continue
		}
		for name, ids := range lib.groups[kind] {
			groups[name] = append(groups[name], ids)
		}
	}
	if len(groups) > 0 {
		size := s.state.displaySettings().Groups
		names := make([]string, 0, len(groups))
		for name := range groups {
			names = append(names, name)
		}
		slices.SortFunc(names, groupNameOrder())
		if groups[p.Selected] == nil {
			p.Selected = names[0]
		}
		p.GroupPages = (len(names)-1)/size + 1
		n, _ := strconv.Atoi(params.Get("groupPage"))
		if n < 1 {
			n = slices.Index(names, p.Selected)/size + 1
		}
		p.GroupPage = min(n, p.GroupPages)
		start := (p.GroupPage - 1) * size
		p.Names = names[start:min(start+size, len(names))]
	}
	lists := groups[p.Selected]
	total := 0
	for _, list := range lists {
		total += len(list)
	}
	size := s.state.pageSize()
	p.Pages = max(1, (total-1)/size+1)
	n, _ := strconv.Atoi(params.Get("page"))
	p.Page = min(max(1, n), p.Pages)
	start := (p.Page - 1) * size
	books := []shelfBook{}
	order := s.titleOrder()
	// Merge pre-sorted library lists only up to the requested page.
	for i := 0; i < min(total, start+size); i++ {
		best := -1
		for j, list := range lists {
			if len(list) > 0 && (best < 0 || order(list[0], lists[best][0]) < 0) {
				best = j
			}
		}
		id := lists[best][0]
		lists[best] = lists[best][1:]
		if i < start {
			continue
		}
		b := s.books[id]
		books = append(books, compactBook(b))
		for _, other := range s.home[b.Library].editions[workPath(b)] {
			if other != id && (kind != "series" || s.books[other].supportsSeries()) {
				books = append(books, compactBook(s.books[other]))
			}
		}
	}
	return books, p
}
