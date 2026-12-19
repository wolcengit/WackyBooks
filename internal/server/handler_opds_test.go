package server

import (
	"encoding/json"
	"encoding/xml"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newCatalogTestServer(t *testing.T) (*Server, map[string]Book) {
	t.Helper()
	root := t.TempDir()
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec(`INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(1,'lib','A','/books',0),(2,'other','B','/private',1);
 INSERT INTO readers VALUES(1,'owner',1);
 INSERT INTO users(id,username,source,password_hash,disabled) VALUES(1,'reader','local','',0);
 INSERT INTO grants(reader_id,library_id) VALUES(1,1);
 INSERT INTO lists VALUES(1,1,'favorites');`)
	if err != nil {
		t.Fatal(err)
	}
	s := Server{db: db, state: State{BooksPerPage: 1, Libraries: []Library{{ID: 1, Name: "A & B", Directory: root}, {ID: 2, Name: "Private"}}, Users: map[string]User{"owner": {Username: "reader", Source: "local", PasswordHash: passwordHash("test-pass", token()), LibraryIDs: []int64{1}}}}}
	books := map[string]Book{
		"one":   {Metadata: Metadata{Title: "原始书名", Authors: []string{"张三"}, Publisher: "出版社", Description: "简介"}, DisplayName: "A & <一>", Format: "epub", Library: 1, Path: "a.epub", Added: time.Now()},
		"two":   {Metadata: Metadata{Title: "B", Authors: []string{"张三"}}, Format: "pdf", Library: 1, Path: "b.pdf", Added: time.Now()},
		"three": {Metadata: Metadata{Title: "Private", Authors: []string{"张三"}}, Format: "epub", Library: 2, Path: "c.epub", Added: time.Now()},
		"image": {Metadata: Metadata{Title: "Image"}, Format: "jpg", Library: 1, Path: "img.jpg", Added: time.Now()},
	}
	if err = s.indexBooks(books); err != nil {
		t.Fatal(err)
	}
	if err = s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO favorites(list_id,book_id,sequence) VALUES(1,?,1),(1,?,2)`, books["two"].ID, books["three"].ID); err != nil {
		t.Fatal(err)
	}
	return &s, books
}

func TestOPDSCatalog(t *testing.T) {
	t.Run("Basic", func(t *testing.T) { testOPDSCatalog(t, false) })
	t.Run("DeviceKeyURL", func(t *testing.T) { testOPDSCatalog(t, true) })
}

func testOPDSCatalog(t *testing.T, keyInPath bool) {
	s, books := newCatalogTestServer(t)
	base := "/opds"
	if keyInPath {
		s.deviceCipher = testDeviceCipher(t)
		w := httptest.NewRecorder()
		s.opdsKeys(w, httptest.NewRequest("POST", "/api/opds/keys", strings.NewReader(`{"Name":"Reader"}`)), Session{readerID: "owner"})
		var key opdsKey
		if err := json.Unmarshal(w.Body.Bytes(), &key); err != nil || key.Secret == "" {
			t.Fatal("missing device key")
		}
		base += "/" + key.Secret
	}
	root := s.state.Libraries[0].Directory
	if err := os.WriteFile(filepath.Join(root, "a.epub"), []byte("abcdef"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(root, "a.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	f.Close()
	mux := http.NewServeMux()
	s.registerOPDS(mux)
	get := func(path string, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if !keyInPath {
			r.SetBasicAuth("reader", "test-pass")
		}
		if code == 206 {
			r.Header.Set("Range", "bytes=1-3")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if keyInPath && (w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Set-Cookie") != "") {
			t.Fatal("unexpected headers", w.Header())
		}
		return w
	}
	feed := func(path string, count int) opdsFeed {
		t.Helper()
		w := get(path, 200)
		var result opdsFeed
		if err := xml.Unmarshal(w.Body.Bytes(), &result); err != nil || len(result.Entries) != count || strings.Contains(w.Body.String(), "Private") || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/atom+xml") {
			t.Fatalf("%s: %v %s", path, err, w.Body)
		}
		return result
	}
	link := func(links []opdsLink, rel string) string {
		t.Helper()
		for _, l := range links {
			if l.Rel == rel {
				return l.Href
			}
		}
		t.Fatal("missing link", rel)
		return ""
	}
	catalog := feed(base, 3)
	if link(catalog.Links, "start") != base || link(feed(base+"/", 3).Links, "self") != base {
		t.Fatal("incorrect catalog root")
	}
	libraries := feed(link(catalog.Entries[1].Links, "subsection"), 1)
	if libraries.Entries[0].Title != "A & B" {
		t.Fatal(libraries)
	}
	first := feed(link(libraries.Entries[0].Links, "subsection"), 1)
	entry := first.Entries[0]
	if entry.Title != "A & <一>" || entry.Authors[0].Name != "张三" {
		t.Fatal(entry)
	}
	second := feed(link(first.Links, "next"), 1)
	if second.Entries[0].Title != "b" || link(second.Links, "previous") != base+"/books?library=1" {
		t.Fatal(second)
	}
	download := link(entry.Links, "http://opds-spec.org/acquisition")
	w := get(download, 206)
	if w.Body.String() != "bcd" || w.Header().Get("Content-Type") != "application/epub+zip" {
		t.Fatal(w.Header(), w.Body)
	}
	if get(link(entry.Links, "http://opds-spec.org/image"), 200).Header().Get("Content-Type") != "image/png" {
		t.Fatal("cover missing")
	}
	if feed(link(catalog.Entries[2].Links, "subsection"), 1).Entries[0].Title != "b" {
		t.Fatal("wrong favorite")
	}
	search := get(link(catalog.Links, "search"), 200)
	if !strings.Contains(search.Body.String(), base+"/search?q={searchTerms}") {
		t.Fatal(search.Body)
	}
	results := feed(base+"/search?q=张三", 1)
	last := feed(link(results.Links, "next"), 1)
	for _, l := range last.Links {
		if l.Rel == "next" {
			t.Fatal("unexpected extra results")
		}
	}
	get(base+"/books?library=2", 404)
	private := link(opdsPublication(books["three"]).Links, "http://opds-spec.org/acquisition")
	get(base+strings.TrimPrefix(private, "/opds"), 404)
	get(base+"/books?page=0", 400)
	u := s.state.Users["owner"]
	u.LibraryIDs = nil
	s.state.Users["owner"] = u
	get(download, 404)
	u.Disabled = true
	s.state.Users["owner"] = u
	get(base, 401)
}

func TestOPDSChallenge(t *testing.T) {
	s := Server{}
	mux := http.NewServeMux()
	s.registerOPDS(mux)
	for _, path := range []string{"/opds", "/opds/books", "/opds/book/1/cover", "/opds/book/1/download.epub"} {
		r := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 401 || !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "Basic ") {
			t.Fatal(path, w.Code, w.Header())
		}
	}
	r := httptest.NewRequest("GET", "/opds", nil)
	r.SetBasicAuth("Admin", "test-pass")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 401 || s.state.Password != "" {
		t.Fatal("unexpected admin setup")
	}
	s.state.Password = passwordHash("test-pass", token())
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Set-Cookie") != "" {
		t.Fatal(w.Code, w.Header())
	}
}
