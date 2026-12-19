package server

import (
	"context"
	"database/sql"
	"encoding/xml"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxCatalogPage  = 100000000
	opdsNavigation  = "application/atom+xml;profile=opds-catalog;kind=navigation"
	opdsAcquisition = "application/atom+xml;profile=opds-catalog;kind=acquisition"
	opdsSearchType  = "application/opensearchdescription+xml"
)

var opdsMedia = map[string]string{
	"epub": "application/epub+zip", "pdf": "application/pdf", "txt": "text/plain",
	"mobi": "application/x-mobipocket-ebook", "azw": "application/vnd.amazon.ebook", "azw3": "application/vnd.amazon.ebook",
	"chm": "application/vnd.ms-htmlhelp",
	"fb2": "application/x-fictionbook+xml", "cbz": "application/vnd.comicbook+zip", "md": "text/markdown",
}

type opdsLink struct {
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
	Type string `xml:"type,attr,omitempty"`
}
type opdsEntry struct {
	ID        string       `xml:"id"`
	Title     string       `xml:"title"`
	Updated   string       `xml:"updated"`
	Authors   []opdsAuthor `xml:"author"`
	Publisher string       `xml:"dc:publisher,omitempty"`
	Language  string       `xml:"dc:language,omitempty"`
	Summary   string       `xml:"summary,omitempty"`
	Links     []opdsLink   `xml:"link"`
}
type opdsAuthor struct {
	Name string `xml:"name"`
}
type opdsFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	DC      string      `xml:"xmlns:dc,attr"`
	ID      string      `xml:"id"`
	Title   string      `xml:"title"`
	Updated string      `xml:"updated"`
	Author  opdsAuthor  `xml:"author"`
	Links   []opdsLink  `xml:"link"`
	Entries []opdsEntry `xml:"entry"`
}

func (feed *opdsFeed) section(title, href, kind string) {
	feed.Entries = append(feed.Entries, opdsEntry{ID: "urn:wackybooks:section:" + bookKey("opds", href), Title: title, Updated: feed.Updated, Links: []opdsLink{{"subsection", href, kind}}})
}

func opdsPublication(b Book) opdsEntry {
	id := strconv.FormatInt(b.ID, 10)
	base := "/opds/book/" + id + "/"
	entry := opdsEntry{ID: "urn:wackybooks:book:" + id, Title: b.displayTitle(), Updated: b.Added.UTC().Format(time.RFC3339), Publisher: b.Publisher, Language: b.Language, Summary: b.Description}
	for _, author := range b.Authors {
		entry.Authors = append(entry.Authors, opdsAuthor{author})
	}
	entry.Links = []opdsLink{
		{"http://opds-spec.org/acquisition", base + "download." + b.Format, opdsMedia[b.Format]},
		{"http://opds-spec.org/image", base + "cover", ""},
		{"http://opds-spec.org/image/thumbnail", base + "cover", ""},
	}
	return entry
}

func opdsXML(w http.ResponseWriter, kind string, value any) {
	data, err := xml.Marshal(value)
	if err != nil {
		logFailure(w, "opds_xml", err)
		http.Error(w, "Catalog unavailable", 500)
		return
	}
	w.Header().Set("Content-Type", kind+";charset=utf-8")
	w.Write([]byte(xml.Header))
	w.Write(data)
}

func opdsSearchDescription(w http.ResponseWriter, r *http.Request, base string) {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	doc := struct {
		XMLName     xml.Name `xml:"http://a9.com/-/spec/opensearch/1.1/ OpenSearchDescription"`
		ShortName   string
		Description string
		URL         struct {
			Type     string `xml:"type,attr"`
			Template string `xml:"template,attr"`
		} `xml:"Url"`
	}{ShortName: "WackyBooks", Description: "搜索已授权书库中的图书"}
	doc.URL.Type = opdsAcquisition
	doc.URL.Template = scheme + "://" + r.Host + base + "/search?q={searchTerms}"
	opdsXML(w, opdsSearchType, doc)
}

func (s *Server) opdsCatalog(w http.ResponseWriter, r *http.Request, session Session, base, path string) {
	params := r.URL.Query()
	page := 1
	if params.Has("page") {
		n, err := strconv.Atoi(params.Get("page"))
		if err != nil || n < 1 || n > maxCatalogPage {
			http.Error(w, "Invalid page", 400)
			return
		}
		page = n
	}
	query := url.Values{}
	kind := opdsNavigation
	feed := opdsFeed{DC: "http://purl.org/dc/terms/", Title: "WackyBooks", Updated: time.Now().UTC().Format(time.RFC3339), Author: opdsAuthor{"WackyBooks"}}
	s.mu.Lock()
	size := s.state.pageSize()
	s.mu.Unlock()
	offset := (page - 1) * size
	more := false
	switch path {
	case "/opds":
		feed.section("全部图书", "/opds/books", opdsAcquisition)
		feed.section("按书库浏览", "/opds/libraries", opdsNavigation)
		feed.section("我的收藏", "/opds/favorites", opdsAcquisition)
	case "/opds/libraries":
		feed.Title = "按书库浏览"
		s.mu.Lock()
		for _, lib := range s.state.Libraries {
			if !s.canAccessLibrary(session, lib.ID) {
				continue
			}
			if offset > 0 {
				offset--
				continue
			}
			if len(feed.Entries) == size {
				more = true
				break
			}
			feed.section(lib.Name, fmt.Sprintf("/opds/books?library=%d", lib.ID), opdsAcquisition)
		}
		s.mu.Unlock()
	default:
		kind = opdsAcquisition
		feed.Title = "全部图书"
		var filter catalogFilter
		if params.Has("library") {
			library, err := strconv.ParseInt(params.Get("library"), 10, 64)
			if err != nil || library <= 0 {
				http.Error(w, "Invalid library", 400)
				return
			}
			found := false
			s.mu.Lock()
			for _, lib := range s.state.Libraries {
				if lib.ID == library && s.canAccessLibrary(session, library) {
					found = true
					feed.Title = lib.Name
					break
				}
			}
			s.mu.Unlock()
			if !found {
				http.NotFound(w, r)
				return
			}
			query.Set("library", strconv.FormatInt(library, 10))
			filter.library = library
		}
		if path == "/opds/favorites" {
			feed.Title = "我的收藏"
			filter.favorites = true
		}
		if path == "/opds/search" {
			q := strings.TrimSpace(params.Get("q"))
			if !filter.setSearch(q) {
				http.Error(w, "Search too long", 400)
				return
			}
			feed.Title = "搜索结果"
			query.Set("q", q)
		}
		books, hasMore, err := s.catalogBooks(r.Context(), session, filter, size, offset)
		if err != nil {
			logFailure(w, "opds_query", err)
			http.Error(w, "Catalog unavailable", 500)
			return
		}
		more = hasMore
		for _, book := range books {
			feed.Entries = append(feed.Entries, opdsPublication(book))
		}
	}
	link := func(n int) string {
		query.Del("page")
		if n > 1 {
			query.Set("page", strconv.Itoa(n))
		}
		return (&url.URL{Path: path, RawQuery: query.Encode()}).String()
	}
	feed.ID = "urn:wackybooks:feed:" + bookKey("opds", link(1))
	feed.Links = []opdsLink{{"self", link(page), kind}, {"start", "/opds", opdsNavigation}, {"search", "/opds/search.xml", opdsSearchType}}
	if page > 1 {
		feed.Links = append(feed.Links, opdsLink{"first", link(1), kind}, opdsLink{"previous", link(page - 1), kind})
	}
	if more {
		feed.Links = append(feed.Links, opdsLink{"next", link(page + 1), kind})
	}
	// Keep Atom IDs independent of credentials. Only outgoing links need the key.
	if base != "/opds" {
		setBase := func(links []opdsLink) {
			for i, link := range links {
				links[i].Href = base + strings.TrimPrefix(link.Href, "/opds")
			}
		}
		setBase(feed.Links)
		for _, entry := range feed.Entries {
			setBase(entry.Links)
		}
	}
	logFields(w, slog.Int("page", page), slog.Int("results", len(feed.Entries)))
	opdsXML(w, kind, feed)
}

type catalogFilter struct {
	library   int64
	favorites bool
	words     []string
}

func (f *catalogFilter) setSearch(q string) bool {
	f.words = strings.Fields(strings.ToLower(q))
	return len(q) <= 1024 && len(f.words) <= 24
}

// OPDS and MCP use the same format, grant, and personal favorites filters.
func (s *Server) catalogBooks(ctx context.Context, session Session, filter catalogFilter, size, offset int) ([]Book, bool, error) {
	sqlQuery := "SELECT b.id" + visibleBooks + ` AND b.format IN ('epub','pdf','txt','mobi','azw','azw3','fb2','cbz','chm','md')`
	args := []any{session.Admin, session.readerID}
	if filter.library != 0 {
		sqlQuery += " AND b.library_id=?"
		args = append(args, filter.library)
	}
	if filter.favorites {
		sqlQuery += ` AND b.id IN (SELECT f.book_id FROM favorites f JOIN lists l ON l.id=f.list_id WHERE l.reader_id=(SELECT id FROM readers WHERE public_key=?))`
		args = append(args, session.readerID)
	}
	for _, word := range filter.words {
		sqlQuery += " AND instr(b.search_text,?)>0"
		args = append(args, word)
	}
	// Fetch one extra ID instead of counting or loading the whole catalog.
	ids := make([]int64, 0, size+1)
	err := readRowsContext(ctx, s.db, sqlQuery+" ORDER BY b.title,b.id LIMIT ? OFFSET ?", func(rows *sql.Rows) error {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
		return nil
	}, append(args, size+1, offset)...)
	if err != nil {
		return nil, false, err
	}
	books := make([]Book, 0, min(size, len(ids)))
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids[:min(size, len(ids))] {
		if b, ok := s.accessibleBook(session, id); ok && opdsMedia[b.Format] != "" {
			books = append(books, b)
		}
	}
	return books, len(ids) > size, nil
}
