package server

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestDisplaySettingsMigration(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`ALTER TABLE settings DROP COLUMN page_sizes;
 UPDATE settings SET books_per_page=31;
 INSERT INTO books(id,public_key,format) VALUES(1,'csv','csv'),(2,'pdf','pdf');
 INSERT INTO readers(id,public_key) VALUES(1,'reader');
 INSERT INTO reading(reader_id,book_id,position,opened_ms) VALUES(1,1,3,10),(1,2,4,10);
 PRAGMA user_version=17;`)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	state, err := loadSettings(db)
	want := defaultDisplaySettings()
	want.BooksPerPage = 31
	if err != nil || state.displaySettings() != want {
		t.Fatalf("settings after upgrade: %+v, %v", state.displaySettings(), err)
	}
	var csv, pdf int
	if err = db.QueryRow(`SELECT (SELECT position FROM reading WHERE book_id=1),
 (SELECT position FROM reading WHERE book_id=2)`).Scan(&csv, &pdf); err != nil || csv != 150 || pdf != 4 {
		t.Fatalf("reading positions: CSV=%d PDF=%d, %v", csv, pdf, err)
	}
}

func TestDisplaySettings(t *testing.T) {
	s := aiFixture(t)
	aiRequest(t, s, "reader", "GET", "settings", nil, 403)
	aiRequest(t, s, "reader", "POST", "settings", map[string]int{"BooksPerPage": 4}, 403)
	var data struct{ Current, Defaults displaySettings }
	raw := aiRequest(t, s, "admin", "GET", "settings", nil, 200)
	if err := json.Unmarshal([]byte(raw), &data); err != nil || data.Current != defaultDisplaySettings() || data.Current != data.Defaults {
		t.Fatal(raw, err)
	}
	for _, bad := range []any{0, -1, 101, 2.5, "4"} {
		aiRequest(t, s, "admin", "POST", "settings", map[string]any{"BooksPerPage": 5, "Groups": bad}, 400)
	}
	if s.state.displaySettings() != data.Current {
		t.Fatal("invalid settings were applied")
	}
	want := displaySettings{BooksPerPage: 100, pageSizes: pageSizes{
		Home: 15, Groups: 3, Search: 4, CSV: 5, AudioHome: 6, Audio: 7, Video: 8,
		Libraries: 9, LibraryGroups: 2, AI: 3, Users: 4, Tasks: 1,
	}}
	for i := 1; i <= 6; i++ {
		s.tasks = append(s.tasks, BackgroundTask{ID: int64(i)})
	}
	aiRequest(t, s, "admin", "POST", "settings", want, 200)
	aiRequest(t, s, "admin", "POST", "settings", map[string]int{"BooksPerPage": 2}, 200)
	want.BooksPerPage = 2
	state, err := loadSettings(s.db)
	if err != nil || state.displaySettings() != want || s.state.displaySettings() != want {
		t.Fatalf("persisted settings: %+v, %v", state.displaySettings(), err)
	}
	books := map[string]Book{}
	for i := 1; i <= 16; i++ {
		name := fmt.Sprintf("分类%d", i)
		books[name] = Book{Library: 1, Path: name + ".txt", Format: "txt", Metadata: Metadata{Authors: []string{name}}}
	}
	if err = s.indexBooks(books); err != nil {
		t.Fatal(err)
	}
	if err = s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 6; i++ {
		name := fmt.Sprintf("reader%d", i)
		s.state.Users[name] = User{Username: name}
		if _, err := s.db.Exec(`INSERT INTO ai_jobs(kind,scope,selection,status,created,model)
 VALUES('authors','all','{}','completed',0,'demo')`); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		path         string
		items, pages int
	}{
		{"tasks?page=1&revision=1:0", 1, 6},
		{"users?page=1", 4, 2},
		{"ai/jobs?page=2", 3, 2},
		{"library/groups?kind=authors&page=2", 2, 8},
	} {
		raw := aiRequest(t, s, "admin", "GET", tc.path, nil, 200)
		var page struct {
			Items []json.RawMessage
			Pages int
		}
		if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Items) != tc.items || page.Pages != tc.pages {
			t.Fatalf("%s: %s", tc.path, raw)
		}
	}
	for _, tc := range []struct {
		path          string
		books, groups int
	}{
		{"catalog?view=home", 15, 0},
		{"catalog?view=authors&groupPage=2", 1, 3},
		{"catalog?view=library&library=1", 2, 0},
		{"search?q=分类", 4, 0},
	} {
		raw := aiRequest(t, s, "admin", "GET", tc.path, nil, 200)
		var page struct {
			Books  []shelfBook
			Browse browsePage
		}
		if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Books) != tc.books || len(page.Browse.Names) != tc.groups {
			t.Fatalf("%s: %s", tc.path, raw)
		}
	}
}
