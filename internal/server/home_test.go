package server

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestHomeWorks(t *testing.T) {
	s := Server{books: map[int64]Book{}}
	for id := int64(1); id <= 30; id++ {
		s.books[id] = Book{ID: id, Library: 1, Path: strconv.FormatInt(id, 10) + ".pdf", Added: time.Unix(id, 0)}
	}
	s.books[31] = Book{ID: 31, Library: 1, Path: "1.epub"}
	s.books[32] = Book{ID: 32, Library: 2, Path: "1.pdf", Added: time.Unix(40, 0)}
	s.rebuildHome(0)
	reading := map[int64]Reading{1: {}, 31: {}, 30: {}}
	books, count := s.homeBooks(map[int64]bool{1: true, 2: true}, reading)
	seen := map[int64]bool{}
	for _, b := range books {
		seen[b.ID] = true
	}
	if count != 31 || len(books) != 12 || !seen[1] || !seen[31] || !seen[32] || !seen[22] || seen[21] {
		t.Fatalf("count=%d books=%v", count, seen)
	}
	s.state.PageSizes = defaultDisplaySettings().pageSizes
	s.state.PageSizes.Home = 20
	books, _ = s.homeBooks(map[int64]bool{1: true}, nil)
	if len(books) != 20 {
		t.Fatalf("resized home without reindexing: got %d books", len(books))
	}
	s.state.PageSizes.Home = 10
	delete(s.books, 32)
	s.rebuildHome(2)
	books, count = s.homeBooks(map[int64]bool{1: true, 2: true}, nil)
	if count != 30 || len(books) != 10 {
		t.Fatalf("after rescan: %d works, %d books", count, len(books))
	}
}

func TestBrowsePaging(t *testing.T) {
	s := Server{state: State{BooksPerPage: 1}, books: map[int64]Book{}}
	for i := int64(1); i <= 27; i++ {
		name := strconv.Itoa(int(i))
		s.books[i] = Book{ID: i, Library: 1, Path: "dir/" + name + ".pdf", Metadata: Metadata{Authors: []string{name, name}, Title: "B" + name, Publisher: "P", Series: "S"}}
	}
	s.books[28] = Book{ID: 28, Library: 1, Path: "dir/1.epub", Metadata: Metadata{Title: "B1", Authors: []string{"1"}, Publisher: "P"}}
	s.books[29] = Book{ID: 29, Library: 2, Path: "a.pdf", Metadata: Metadata{Title: "A", Publisher: "P", Series: "S"}}
	s.rebuildHome(0)
	visible := map[int64]bool{1: true, 2: true}
	for _, kind := range []string{"publishers", "series"} {
		books, p := s.browse(url.Values{"view": {kind}, "page": {"2"}}, visible)
		if p.Pages != 28 || len(books) != 2 || books[0].Title != "B1" {
			t.Fatalf("%s: %+v %v", kind, p, books)
		}
	}
	delete(visible, 2)
	books, p := s.browse(url.Values{"view": {"authors"}, "name": {"1"}, "groupPage": {"2"}}, visible)
	if len(p.Names) != 3 || p.GroupPages != 2 || p.Pages != 1 || len(books) != 2 {
		t.Fatalf("authors: %+v %v", p, books)
	}
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s.db = db
	books, p, err = s.libraryPage(t.Context(), url.Values{"view": {"library"}, "library": {"1"}, "name": {"dir"}}, visible)
	if err != nil || len(books) != 2 || p.Pages != 27 {
		t.Fatalf("directory: %+v %v", p, books)
	}
	books, _, err = s.libraryPage(t.Context(), url.Values{"view": {"library"}, "library": {"2"}}, visible)
	if err != nil || len(books) != 0 {
		t.Fatal("private library returned books", err)
	}
}

func TestBrowseGroupNameOrder(t *testing.T) {
	s := Server{books: map[int64]Book{}}
	names := []string{"安宁"}
	for i := 1; i <= 26; i++ {
		names = append(names, "系列"+strconv.Itoa(i))
	}
	names = append(names, "张三")
	for i, name := range names {
		id := int64(len(names) - i)
		s.books[id] = Book{ID: id, Library: 1 + id%2, Path: name + ".txt",
			Metadata: Metadata{Authors: []string{name}, Publisher: name, Series: name}}
	}
	s.rebuildHome(0)
	visible := map[int64]bool{1: true, 2: true}
	for _, kind := range []string{"publishers", "authors", "series"} {
		_, first := s.browse(url.Values{"view": {kind}}, visible)
		_, second := s.browse(url.Values{"view": {kind}, "groupPage": {"2"}}, visible)
		if first.Selected != names[0] || first.GroupPages != 2 || !slices.Equal(first.Names, names[:24]) || !slices.Equal(second.Names, names[24:]) {
			t.Errorf("%s: first=%+v second=%+v", kind, first, second)
		}
		books, selected := s.browse(url.Values{"view": {kind}, "name": {"系列24"}}, visible)
		if selected.GroupPage != 2 || selected.Selected != "系列24" || len(books) != 1 || books[0].Path != "系列24.txt" {
			t.Errorf("%s: selected=%+v books=%v", kind, selected, books)
		}
	}
}

func TestPersonalCatalog(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(1,'lib','Books','/books',0);
 INSERT INTO books(id,public_key,library_id,active) VALUES(1,'a',1,1),(2,'b',1,1),(3,'c',1,1);
 INSERT INTO readers VALUES(1,'owner',1);
 INSERT INTO lists VALUES(1,1,'list');
 INSERT INTO favorites(list_id,book_id,sequence) VALUES(1,1,1),(1,2,2),(1,3,3);
 INSERT INTO tags(id,reader_id,name) VALUES(1,1,'tag');
 INSERT INTO book_tags(tag_id,book_id) VALUES(1,1),(1,2),(1,3);
 INSERT INTO reading(reader_id,book_id,position,opened_ms) VALUES(1,1,4,1),(1,3,9,2);`)
	if err != nil {
		t.Fatal(err)
	}
	s := Server{db: db, state: State{BooksPerPage: 1, Libraries: []Library{{ID: 1}}}, books: map[int64]Book{
		1: {ID: 1, Library: 1, Path: "a.pdf", Format: "pdf"}, 2: {ID: 2, Library: 1, Path: "a.epub", Format: "epub"}, 3: {ID: 3, Library: 1, Path: "b.pdf", Format: "pdf"}}}
	s.rebuildHome(0)
	for view, want := range map[string]int{"meta": 0, "search": 0, "read&name=3": 1, "favorites": 2, "favorites&list:list=2": 1, "tags&name=1&page=2": 1} {
		w := httptest.NewRecorder()
		s.catalog(w, httptest.NewRequest("GET", "/api/catalog?view="+view, nil), Session{Admin: true, readerID: "owner"})
		var data struct {
			Books   []shelfBook
			Reading map[int64]Reading
			Formats []string
			Lists   map[string][]int64
			Tags    []tag
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || w.Code != 200 || len(data.Books) != want {
			t.Fatalf("%s: %v %s", view, err, w.Body)
		}
		if want == 1 && (data.Books[0].ID != 3 || len(data.Reading) != 1 || data.Reading[3].Position != 9) {
			t.Fatal(view, w.Body)
		}
		if view == "search" && (len(data.Formats) != 2 || len(data.Tags) != 0 || len(data.Lists) != 0) {
			t.Fatal(view, w.Body)
		}
		if want > 0 && (len(data.Lists["list"]) > want || len(data.Tags) > 0 && len(data.Tags[0].Books) > want) {
			t.Fatal(view, w.Body)
		}
	}
}

func TestAdminPageRequests(t *testing.T) {
	s := Server{state: State{Users: map[string]User{}}}
	for i := 1; i <= 28; i++ {
		id := strconv.Itoa(100 + i)
		s.state.Users[id] = User{Username: id}
		s.tasks = append(s.tasks, BackgroundTask{ID: int64(i)})
	}
	for _, path := range []string{"/api/users?page=2", "/api/tasks?page=2", "/api/tasks?page=2&revision=2:0"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil)
		if r.URL.Path == "/api/users" {
			s.userManagement(w, r)
		} else {
			s.backgroundTasks(w, r)
		}
		var data struct {
			Page, Pages int
			Items       []json.RawMessage
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || data.Page != 2 || data.Pages != 2 {
			t.Fatal(path, w.Body)
		}
		if r.URL.Query().Has("revision") {
			if data.Items != nil {
				t.Fatal(w.Body)
			}
			continue
		}
		if len(data.Items) != 3 {
			t.Fatal(w.Body)
		}
		var item struct{ ID any }
		if err := json.Unmarshal(data.Items[0], &item); err != nil {
			t.Fatal(err)
		}
		if r.URL.Path == "/api/users" && item.ID != "126" || r.URL.Path == "/api/tasks" && item.ID != float64(3) {
			t.Fatal(path, w.Body)
		}
	}
}

func BenchmarkCatalog(b *testing.B) {
	db, err := openStorage(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	s := Server{db: db, books: make(map[int64]Book, 100000)}
	for id := int64(1); id <= 100; id++ {
		s.state.Libraries = append(s.state.Libraries, Library{ID: id})
	}
	for id := int64(1); id <= 100000; id++ {
		name := strconv.FormatInt(id, 10)
		s.books[id] = Book{ID: id, Library: id%100 + 1, Path: name + ".pdf", Format: "pdf", Metadata: Metadata{Title: name}, Added: time.Unix(id, 0)}
	}
	s.rebuildHome(0)
	for _, view := range []string{"home", "publishers", "authors", "series", "library&library=1", "meta", "search", "read&name=1", "favorites", "tags", "shelf"} {
		b.Run(view, func(b *testing.B) {
			r := httptest.NewRequest("GET", "/api/catalog?view="+view, nil)
			for b.Loop() {
				w := httptest.NewRecorder()
				s.catalog(w, r, Session{Admin: true})
				if w.Code != 200 {
					b.Fatal(w.Body)
				}
				b.ReportMetric(float64(w.Body.Len()), "bytes/response")
			}
		})
	}
}
