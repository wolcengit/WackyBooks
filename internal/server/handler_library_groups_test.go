package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLibraryGroupManagement(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`DROP TABLE book_renames; PRAGMA user_version=9;
 INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(1,'one','one','/one',1),(2,'two','two','/two',2);`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	state, err := loadSettings(db)
	if err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour)
	s := Server{db: db, state: state, sessions: map[string]Session{"admin": {Admin: true, Expires: expires}, "reader": {readerID: "other", Expires: expires}}}
	books := func() map[string]Book {
		result := map[string]Book{}
		for _, file := range []string{"one.txt", "one.md", "second.txt"} {
			library := int64(1)
			if file == "second.txt" {
				library = 2
			}
			result[file] = Book{Library: library, Path: file, Metadata: Metadata{Title: "name", Publisher: "原出版社", Authors: []string{"作者甲", "作者乙"}, Series: "原系列"}}
		}
		for i := 0; i < 26; i++ {
			path := fmt.Sprintf("book-%02d.txt", i)
			result[path] = Book{Library: 2, Path: path, Metadata: Metadata{Authors: []string{fmt.Sprintf("writer-%02d", i)}}}
		}
		return result
	}
	scan := func() {
		t.Helper()
		if err := s.indexBooks(books()); err != nil {
			t.Fatal(err)
		}
		if err := s.restoreBookIndex(); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	call := func(session, method, url, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "wacky_session", Value: session})
		w := httptest.NewRecorder()
		s.api(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: status %d: %s", url, body, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	const endpoint = "/api/library/groups"
	call("reader", "GET", endpoint+"?kind=authors", "", 403)
	call("reader", "POST", endpoint, "{}", 403)
	call("reader", "DELETE", endpoint, `{"Kind":"authors","Old":"作者甲"}`, 403)
	call("admin", "GET", endpoint+"?kind=bad", "", 400)
	var meta struct {
		LibraryCounts map[int64]int `json:"libraryCounts"`
	}
	if err := json.Unmarshal([]byte(call("admin", "GET", "/api/catalog?view=meta", "", 200)), &meta); err != nil || meta.LibraryCounts[1] != 1 || meta.LibraryCounts[2] != 27 {
		t.Fatal(meta, err)
	}
	list := func(params string) []groupSummary {
		t.Helper()
		var data struct {
			Items []groupSummary
			Total int
		}
		body := call("admin", "GET", endpoint+"?kind="+params, "", 200)
		if err := json.Unmarshal([]byte(body), &data); err != nil {
			t.Fatal(err)
		}
		return data.Items
	}
	if got := list("authors&q=writer&page=2"); len(got) != 1 || got[0].Name != "writer-25" {
		t.Fatal(got)
	}
	if got := list("authors&q=作者甲"); len(got) != 1 || got[0].Count != 2 {
		t.Fatal(got)
	}
	if _, err := db.Exec(`INSERT INTO readers(public_key) VALUES (''),('other');
 INSERT INTO tags(id,reader_id,name) SELECT 1,id,'mine' FROM readers WHERE public_key='';
 INSERT INTO tags(id,reader_id,name) SELECT 2,id,'private' FROM readers WHERE public_key='other';
 INSERT INTO book_tags SELECT 1,id FROM books WHERE library_id=1;`); err != nil {
		t.Fatal(err)
	}
	if got := list("tags"); len(got) != 1 || got[0].Count != 1 || got[0].Name != "mine" {
		t.Fatal(got)
	}
	rename := func(kind, old, name string, status int) {
		t.Helper()
		call("admin", "POST", endpoint, fmt.Sprintf(`{"Kind":%q,"Old":%q,"Name":%q}`, kind, old, name), status)
	}
	rename("authors", "作者甲", "作者乙", 409)
	rename("authors", "作者甲", " ", 400)
	rename("authors", "作者甲", "新作者", 200)
	rename("authors", "新作者", "最终作者", 200)
	rename("series", "原系列", "新系列", 200)
	rename("publishers", "原出版社", "新出版社", 200)
	rename("publishers", "原出版社", "又改名", 404)
	check := func() {
		t.Helper()
		if got := list("authors&q=最终作者"); len(got) != 1 || got[0].Count != 2 {
			t.Fatal(got)
		}
		if got := list("authors&q=作者甲"); len(got) != 0 {
			t.Fatal(got)
		}
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM books WHERE instr(search_text,'最终作者') AND instr(search_text,'新出版社') AND instr(search_text,'新系列') AND instr(search_text,'作者乙')`).Scan(&count); err != nil || count != 2 {
			t.Fatal(count, err)
		}
	}
	check()
	scan()
	check()
	rename("authors", "作者乙", "作者甲", 200)
	rename("authors", "最终作者", "作者乙", 200)
	scan()
	for _, b := range s.books {
		if b.Library == 1 && strings.Join(b.Authors, ",") != "作者乙,作者甲" {
			t.Fatal("author swap after rescan", b.Authors)
		}
	}

	call("admin", "DELETE", endpoint, `{"Kind":"tags","Old":"mine"}`, 400)
	for kind, old := range map[string]string{"authors": "作者乙", "publishers": "新出版社", "series": "新系列"} {
		body := fmt.Sprintf(`{"Kind":%q,"Old":%q}`, kind, old)
		call("admin", "DELETE", endpoint, body, 200)
		call("admin", "DELETE", endpoint, body, 404)
		call("admin", "DELETE", endpoint, fmt.Sprintf(`{"Kind":%q,"Old":%q}`, kind, unknownGroup[kind]), 400)
	}
	checkDeleted := func() {
		t.Helper()
		for kind, want := range map[string]int{"authors": 2, "publishers": 28, "series": 28} {
			if got := list(kind + "&q=未知"); len(got) != 1 || got[0].Name != unknownGroup[kind] || got[0].Count != want {
				t.Fatalf("%s after deletion: %v", kind, got)
			}
		}
		for _, b := range s.books {
			wantSeries := "未知系列"
			if b.Path == "one.md" {
				wantSeries = ""
			}
			if b.Title == "name" && (b.Publisher != "未知出版社" || b.Series != wantSeries || !slices.Equal(b.Authors, []string{"未知作者", "作者甲"})) {
				t.Fatalf("metadata after deletion: %+v", b.Metadata)
			}
		}
		if got := list("tags"); len(got) != 1 || got[0].Count != 1 {
			t.Fatal("tag associations changed", got)
		}
	}
	checkDeleted()
	scan()
	checkDeleted()
}

func TestLibraryGroupMerge(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES
 (1,'one','one','/one',1),(2,'two','two','/two',2)`); err != nil {
		t.Fatal(err)
	}
	state, err := loadSettings(db)
	if err != nil {
		t.Fatal(err)
	}
	s := Server{db: db, state: state, sessions: map[string]Session{"admin": {Admin: true, Expires: time.Now().Add(time.Hour)}}}
	scan := func() {
		t.Helper()
		books := map[string]Book{
			"a": {Library: 1, Path: "a.epub", Metadata: Metadata{Title: "Z", Authors: []string{"甲", "丙", "乙"}, Publisher: "甲", Series: "甲"}},
			"b": {Library: 1, Path: "a.txt", Metadata: Metadata{Title: "Z", Authors: []string{"乙"}, Publisher: "乙", Series: "乙"}},
			"c": {Library: 1, Path: "c.txt", Metadata: Metadata{Title: "A", Authors: []string{"乙"}, Publisher: "乙", Series: "乙"}},
			"d": {Library: 2, Path: "a.epub", Metadata: Metadata{Title: "Z", Authors: []string{"甲"}, Publisher: "甲", Series: "甲"}},
			"e": {Library: 2, Path: "e.txt"},
		}
		if err := s.indexBooks(books); err != nil {
			t.Fatal(err)
		}
		if err := s.restoreBookIndex(); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	request := func(method, body string, status int) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/library/groups", strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "wacky_session", Value: "admin"})
		w := httptest.NewRecorder()
		s.api(w, req)
		if w.Code != status {
			t.Fatalf("%s: status %d: %s", body, w.Code, w.Body.String())
		}
	}
	change := func(kind, old, name string, merge bool, status int) {
		t.Helper()
		request("POST", fmt.Sprintf(`{"Kind":%q,"Old":%q,"Name":%q,"Merge":%t}`, kind, old, name, merge), status)
	}
	count := func(kind, name string) int {
		for _, item := range s.groupSummaries(kind) {
			if item.Name == name {
				return item.Count
			}
		}
		return 0
	}
	change("tags", "甲", "乙", true, 400)
	for _, kind := range []string{"authors", "publishers", "series"} {
		change(kind, "甲", "乙", false, 409)
		change(kind, "甲", "已消失", true, 404)
		if count(kind, "甲") != 2 || count(kind, "乙") != 2 {
			t.Fatalf("%s changed before confirmation: %v", kind, s.groupSummaries(kind))
		}
		change(kind, "甲", "乙", true, 200)
		change(kind, "甲", "乙", true, 404)
		ids := s.home[1].groups[kind]["乙"]
		if count(kind, "甲") != 0 || count(kind, "乙") != 3 || len(ids) != 2 || s.books[ids[0]].Path != "c.txt" || s.books[ids[1]].Path != "a.epub" {
			t.Fatalf("bad merged index for %s: %v, %v", kind, s.groupSummaries(kind), ids)
		}
	}
	check := func(name string) {
		t.Helper()
		for _, b := range s.books {
			if b.Path == "e.txt" {
				continue
			}
			want := []string{name}
			if b.Path == "a.epub" && b.Library == 1 {
				want = append(want, "丙")
			}
			if !slices.Equal(b.Authors, want) || b.Publisher != "乙" || b.Series != "乙" {
				t.Fatalf("unexpected merged metadata: %+v", b.Metadata)
			}
		}
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM books WHERE instr(search_text,'甲')`).Scan(&n); err != nil || n != 0 {
			t.Fatal("stale search terms", n, err)
		}
	}
	check("乙")
	scan()
	check("乙")
	change("authors", "乙", "丁", false, 200)
	check("丁")
	change("authors", "未知作者", "丁", true, 200)
	scan()
	check("丁")
	if count("authors", "丁") != 4 || count("authors", "未知作者") != 0 {
		t.Fatal(s.groupSummaries("authors"))
	}

	request("POST", `{"Kind":"authors","Names":[],"Name":"合集","Merge":true}`, 400)
	request("POST", `{"Kind":"authors","Names":["丁","丙"],"Name":"合集"}`, 400)
	request("DELETE", `{"Kind":"authors","Names":["丁","不存在"]}`, 404)
	if count("authors", "丁") != 4 || count("authors", "丙") != 1 {
		t.Fatal("partial update on invalid selection")
	}
	request("POST", `{"Kind":"authors","Names":["丁","丙"],"Name":" 合集 ","Merge":true}`, 200)
	request("POST", `{"Kind":"publishers","Names":["未知出版社","乙"],"Name":"乙","Merge":true}`, 200)
	request("DELETE", `{"Kind":"series","Names":["乙","未知系列"]}`, 200)
	change("authors", "合集", "最终署名", false, 200)
	checkBatch := func() {
		t.Helper()
		for kind, name := range map[string]string{"authors": "最终署名", "publishers": "乙", "series": "未知系列"} {
			if len(s.groupSummaries(kind)) != 1 || count(kind, name) != 4 {
				t.Fatalf("bad batch index: %s %v", kind, s.groupSummaries(kind))
			}
		}
		for _, b := range s.books {
			if !slices.Equal(b.Authors, []string{"最终署名"}) || b.Publisher != "乙" {
				t.Fatalf("bad batch metadata: %+v", b.Metadata)
			}
		}
	}
	checkBatch()
	scan()
	checkBatch()
}

func TestLibraryGroupNameOrder(t *testing.T) {
	s := aiFixture(t)
	if _, err := s.db.Exec(`INSERT INTO readers(public_key) VALUES ('')`); err != nil {
		t.Fatal(err)
	}
	names := []string{"安宁"}
	for i := 1; i <= 26; i++ {
		names = append(names, fmt.Sprintf("系列%d", i))
	}
	names = append(names, "张三")
	books := map[string]Book{}
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		path := name + ".txt"
		books[path] = Book{Library: 1, Format: "txt", Path: path, Metadata: Metadata{Publisher: name, Authors: []string{name}, Series: name}}
		if _, err := s.db.Exec(`INSERT INTO tags(reader_id,name) SELECT id,? FROM readers WHERE public_key=''`, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.indexBooks(books); err != nil {
		t.Fatal(err)
	}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"titles", "publishers", "authors", "series", "tags"} {
		for _, tc := range []struct {
			params string
			want   []string
		}{
			{"&page=1", names[:25]},
			{"&page=2", names[25:]},
			{"&q=系列&page=2", []string{"系列26"}},
		} {
			var response struct{ Items []groupSummary }
			raw := aiRequest(t, s, "admin", "GET", "library/groups?kind="+kind+tc.params, nil, 200)
			if err := json.Unmarshal([]byte(raw), &response); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, item := range response.Items {
				got = append(got, item.Name)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("%s%s: got %v, want %v", kind, tc.params, got, tc.want)
			}
		}
	}
}

func TestLibraryGroupSameTitleOrder(t *testing.T) {
	s := aiFixture(t)
	if _, err := s.db.Exec(`UPDATE libraries SET name='书库10' WHERE id=1;
 INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(2,'two','书库2','/two',2)`); err != nil {
		t.Fatal(err)
	}
	state, err := loadSettings(s.db)
	if err != nil {
		t.Fatal(err)
	}
	s.state = state
	if err := s.indexBooks(map[string]Book{
		"a": {Library: 1, Format: "txt", Path: "1/同名.txt"},
		"b": {Library: 2, Format: "txt", Path: "10/同名.txt"},
		"c": {Library: 2, Format: "txt", Path: "2/同名.txt"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	var response struct{ Items []shelfBook }
	raw := aiRequest(t, s, "admin", "GET", "library/groups?kind=titles&source=同名", nil, 200)
	if err := json.Unmarshal([]byte(raw), &response); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, item := range response.Items {
		paths = append(paths, item.Path)
	}
	if !slices.Equal(paths, []string{"2/同名.txt", "10/同名.txt", "1/同名.txt"}) {
		t.Fatal(paths)
	}
}
