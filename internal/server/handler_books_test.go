package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBrowseDirectoriesRequiresAdmin(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "Books"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("ignored"), 0600); err != nil {
		t.Fatal(err)
	}

	expires := time.Now().Add(time.Minute)
	s := &Server{sessions: map[string]Session{
		"reader": {Expires: expires},
		"admin":  {Admin: true, Expires: expires},
	}}
	request := func(path, session string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if session != "" {
			req.AddCookie(&http.Cookie{Name: "wacky_session", Value: session})
		}
		recorder := httptest.NewRecorder()
		s.api(recorder, req)
		return recorder
	}

	if got := request("/api/directories", "").Code; got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated request status = %d, want %d", got, http.StatusUnauthorized)
	}
	if got := request("/api/directories", "reader").Code; got != http.StatusForbidden {
		t.Fatalf("reader request status = %d, want %d", got, http.StatusForbidden)
	}

	path := "/api/directories?path=" + url.QueryEscape(root)
	recorder := request(path, "admin")
	if recorder.Code != http.StatusOK {
		t.Fatalf("admin request status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body)
	}
	var listing directoryListing
	if err := json.NewDecoder(recorder.Body).Decode(&listing); err != nil {
		t.Fatal(err)
	}
	if listing.Path != root || len(listing.Directories) != 1 || listing.Directories[0].Name != "Books" {
		t.Fatalf("unexpected directory listing: %#v", listing)
	}
	if got := request("/api/directories?path=relative", "admin").Code; got != http.StatusBadRequest {
		t.Fatalf("relative path status = %d, want %d", got, http.StatusBadRequest)
	}
}

func TestScanLibraryOnlyUpdatesSelectedLibrary(t *testing.T) {
	root := t.TempDir()
	firstDirectory := filepath.Join(root, "first")
	secondDirectory := filepath.Join(root, "second")
	for _, directory := range []string{firstDirectory, secondDirectory} {
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(directory, "subdir"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	firstBook := filepath.Join(firstDirectory, "first.txt")
	secondBook := filepath.Join(secondDirectory, "second.txt")
	if err := os.WriteFile(firstBook, []byte("first book"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondBook, []byte("second book"), 0600); err != nil {
		t.Fatal(err)
	}

	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	addLibrary := func(key, name, directory string, sequence int) Library {
		result, err := db.Exec(`INSERT INTO libraries (public_key,name,directory,sequence) VALUES (?,?,?,?)`, key, name, directory, sequence)
		if err != nil {
			t.Fatal(err)
		}
		id, err := result.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		return Library{ID: id, Name: name, Directory: directory, key: key}
	}
	first := addLibrary("first-library", "First", firstDirectory, 0)
	second := addLibrary("second-library", "Second", secondDirectory, 1)
	s := &Server{
		db:       db,
		state:    State{Libraries: []Library{first, second}},
		books:    map[int64]Book{},
		sessions: map[string]Session{"admin": {Admin: true, Expires: time.Now().Add(time.Minute)}},
	}
	var reportedBook bool
	if err := s.scanScope(second.ID, &scanStats{logger: slog.Default()}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.scanScope(first.ID, &scanStats{logger: slog.Default()}, func(library, book string) {
		if library == first.Name && book != "" {
			reportedBook = true
		}
	}); err != nil {
		t.Fatal(err)
	}
	if !reportedBook {
		t.Fatal("scan did not report a book for the first library")
	}
	if len(s.books) != 2 {
		t.Fatalf("initial scan found %d books, want 2", len(s.books))
	}
	if err := os.Remove(secondBook); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(firstDirectory, "added.txt"), []byte("new book"), 0600); err != nil {
		t.Fatal(err)
	}

	body, err := json.Marshal(struct{ ID int64 }{first.ID})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/library/scan", strings.NewReader(string(body)))
	request.AddCookie(&http.Cookie{Name: "wacky_session", Value: "admin"})
	recorder := httptest.NewRecorder()
	s.api(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("scoped scan endpoint status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.taskMu.Lock()
		task := s.tasks[0]
		s.taskMu.Unlock()
		if task.Status == "completed" {
			if task.Library != first.Name || task.CurrentBook != "" || task.CurrentLibrary != "" ||
				!task.FilesCounted || task.FileIndex != 2 || task.FileTotal != 2 {
				t.Fatalf("unexpected completed task details: %+v", task)
			}
			break
		}
		if task.Status == "failed" || time.Now().After(deadline) {
			t.Fatalf("scoped scan task did not complete: %+v", task)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var firstActive, secondActive int
	if err := db.QueryRow(`SELECT COUNT(*) FROM books WHERE library_id=? AND active=1`, first.ID).Scan(&firstActive); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM books WHERE library_id=? AND active=1`, second.ID).Scan(&secondActive); err != nil {
		t.Fatal(err)
	}
	if firstActive != 2 || secondActive != 1 {
		t.Fatalf("active books after scoped scan = (%d, %d), want (2, 1)", firstActive, secondActive)
	}
	if len(s.books) != 3 {
		t.Fatalf("in-memory scan contains %d books, want 3", len(s.books))
	}
	if len(s.directories[second.ID]) != 1 || s.directories[second.ID][0] != "subdir" {
		t.Fatalf("directory index for the other library was lost: %#v", s.directories)
	}
	restarted := &Server{db: db, state: s.state}
	if err := restarted.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	if len(restarted.tasks) != 0 || len(restarted.books) != 3 {
		t.Fatalf("restored %d books with %d tasks, want 3 books and no tasks", len(restarted.books), len(restarted.tasks))
	}
	for _, book := range restarted.books {
		if book.Library == second.ID {
			continue // This fixture was removed before rescanning the first library.
		}
		f, err := book.open()
		if err != nil {
			t.Fatalf("open restored book %q: %v", book.Path, err)
		}
		f.Close()
	}
}

func TestScanLibraryRequiresAdmin(t *testing.T) {
	expires := time.Now().Add(time.Minute)
	s := &Server{sessions: map[string]Session{
		"reader": {Expires: expires},
		"admin":  {Admin: true, Expires: expires},
	}}
	request := func(session string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/library/scan", strings.NewReader(`{"ID":1}`))
		req.Header.Set("Content-Type", "application/json")
		if session != "" {
			req.AddCookie(&http.Cookie{Name: "wacky_session", Value: session})
		}
		recorder := httptest.NewRecorder()
		s.api(recorder, req)
		return recorder.Code
	}
	if got := request(""); got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated rescan status = %d, want %d", got, http.StatusUnauthorized)
	}
	if got := request("reader"); got != http.StatusForbidden {
		t.Fatalf("reader rescan status = %d, want %d", got, http.StatusForbidden)
	}
}

func TestCatalogRespondsWhileScanWaitsForSQLiteWriter(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	s := &Server{db: db, sessions: map[string]Session{
		"admin": {Admin: true, Expires: time.Now().Add(time.Minute)},
	}}
	s.state.Libraries = []Library{{ID: 1, Directory: t.TempDir()}}
	if _, err := db.Exec("INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(1,'one','test',?,0)", s.state.Libraries[0].Directory); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("UPDATE settings SET password='uncommitted' WHERE id=1"); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	scanDone := make(chan error, 1)
	go func() { scanDone <- s.scanScope(1, &scanStats{logger: slog.Default()}, nil) }()
	defer func() {
		tx.Rollback()
		if err := <-scanDone; err != nil {
			t.Errorf("scan failed: %v", err)
		}
	}()

	deadline := time.Now().Add(time.Second)
	for s.writeMu.TryLock() {
		s.writeMu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("scan did not reach its write phase")
		}
		time.Sleep(time.Millisecond)
	}

	for _, path := range []string{"/api/catalog", "/api/search", "/api/tasks"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(&http.Cookie{Name: "wacky_session", Value: "admin"})
		done := make(chan int, 1)
		go func() {
			recorder := httptest.NewRecorder()
			s.api(recorder, request)
			done <- recorder.Code
		}()
		select {
		case status := <-done:
			if status != http.StatusOK {
				t.Errorf("%s returned %d", path, status)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s blocked while the scan was waiting to write", path)
		}
	}
}

func TestShelfCatalogAndScanStatus(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{
		db: db,
		state: State{
			Libraries: []Library{{ID: 1}, {ID: 2}},
			Users:     map[string]User{"reader": {LibraryIDs: []int64{1}}},
		},
		books: map[int64]Book{
			1: {ID: 1, Library: 1, Metadata: Metadata{Title: "Visible", Description: "Large text", Series: "Series"}},
			2: {ID: 2, Library: 2, Metadata: Metadata{Title: "Private"}},
		},
		tasks:    []BackgroundTask{{Status: "running"}},
		sessions: map[string]Session{"reader": {readerID: "reader", Expires: time.Now().Add(time.Minute)}},
	}
	get := func(path string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(&http.Cookie{Name: "wacky_session", Value: "reader"})
		w := httptest.NewRecorder()
		s.api(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s status %d: %s", path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	s.rebuildHome(0)
	var home struct {
		WorkCount int
		Books     []shelfBook
	}
	if err := json.Unmarshal([]byte(get("/api/catalog?view=home")), &home); err != nil || home.WorkCount != 1 || len(home.Books) != 1 || home.Books[0].ID != 1 {
		t.Fatalf("unexpected home payload: %+v, %v", home, err)
	}
	body := get("/api/catalog?view=shelf")
	if !strings.Contains(body, "Visible") || !strings.Contains(body, "Series") || strings.Contains(body, "Private") || strings.Contains(body, "Large text") {
		t.Fatalf("unexpected shelf payload: %s", body)
	}
	if got := strings.TrimSpace(get("/api/scan/status")); got != "true" {
		t.Fatalf("running scan status = %s", got)
	}
	s.tasks[0].Status = "completed"
	if got := strings.TrimSpace(get("/api/scan/status")); got != "false" {
		t.Fatalf("completed scan status = %s", got)
	}
}
