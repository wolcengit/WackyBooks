package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScanKeepsPublishedBooksAvailable(t *testing.T) {
	s := aiFixture(t)
	root := t.TempDir()
	s.state.Libraries[0].Directory = root
	s.state.Libraries[0].Formats = []string{"txt"}
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name+".txt"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	scan := func() error { return s.scanScope(1, &scanStats{logger: slog.Default()}, nil) }
	write("original")
	write("retired")
	if err := scan(); err != nil {
		t.Fatal(err)
	}
	id := s.home[1].editions["original"][0]
	if _, err := s.db.Exec(fmt.Sprintf(`CREATE TRIGGER protect_unchanged BEFORE UPDATE ON books WHEN OLD.id=%d
 BEGIN SELECT RAISE(ABORT,'unnecessary rewrite'); END`, id)); err != nil {
		t.Fatal(err)
	}
	previous := s.home[1]
	if err := scan(); err != nil || previous != s.home[1] {
		t.Fatal("no-op scan changed the index", err)
	}
	write("incoming")
	if err := os.Remove(filepath.Join(root, "retired.txt")); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/book/{id}/{action}", s.api)
	checkPublished := func() {
		t.Helper()
		for _, endpoint := range []string{"catalog?view=home", "catalog?view=library&library=1", "search?q="} {
			raw := aiRequest(t, s, "admin", "GET", endpoint, nil, 200)
			if !strings.Contains(raw, "original.txt") || !strings.Contains(raw, "retired.txt") || strings.Contains(raw, "incoming.txt") {
				t.Fatalf("partial results: %s", raw)
			}
		}
		r := httptest.NewRequest("GET", fmt.Sprintf("/api/book/%d/file", id), nil)
		r.AddCookie(&http.Cookie{Name: "wacky_session", Value: "admin"})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 200 || w.Body.String() != "original" {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	walking, commit, proceed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		stats := &scanStats{logger: slog.Default(), beforeCommit: func() error {
			close(commit)
			<-proceed
			return nil
		}}
		done <- s.scanScope(1, stats, func(lib, book string) {
			if book == "original" {
				close(walking)
				<-proceed
			}
		})
	}()
	defer close(proceed)
	select {
	case <-walking:
	case <-time.After(3 * time.Second):
		t.Fatal("walk did not start")
	}
	checkPublished()
	aiRequest(t, s, "admin", "POST", "reading", map[string]any{"ID": id, "Position": 7, "Progress": 39}, 200)
	aiRequest(t, s, "admin", "POST", "list", map[string]any{"Book": id, "Action": "toggle", "Name": "我的收藏"}, 200)
	aiRequest(t, s, "admin", "POST", "tags", map[string]any{"Book": id, "Action": "create", "Name": "保留"}, 200)
	proceed <- struct{}{}
	select {
	case <-commit:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("commit did not start")
	}
	checkPublished()
	proceed <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	if len(s.home[1].editions["incoming"]) != 1 || len(s.home[1].editions["retired"]) != 0 || s.books[id].Path != "original.txt" {
		t.Fatal("incorrect published index", s.books)
	}
	var position, favorites, tags int
	if err := s.db.QueryRow(`SELECT position,(SELECT count(*) FROM favorites WHERE book_id=?1),
 (SELECT count(*) FROM book_tags WHERE book_id=?1) FROM reading WHERE book_id=?1`, id).Scan(&position, &favorites, &tags); err != nil || position != 7 || favorites != 1 || tags != 1 {
		t.Fatal(err, position, favorites, tags)
	}

	write("uncommitted")
	failure := errors.New("simulated commit failure")
	if err := s.scanScope(1, &scanStats{logger: slog.Default(), beforeCommit: func() error { return failure }}, nil); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	for range 2 {
		if len(s.books) != 2 || s.books[id].Path != "original.txt" {
			t.Fatal("failed scan changed active books", s.books)
		}
		if err := s.restoreBookIndex(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFormatEditKeepsIndexUntilScanSucceeds(t *testing.T) {
	s := aiFixture(t)
	root := t.TempDir()
	s.state.Libraries[0].Directory = root
	s.state.Libraries[0].Formats = []string{"mp3", "txt"}
	for _, name := range []string{"book.txt", "song.mp3", "movie.mp4"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	scan := func() {
		t.Helper()
		if err := s.scanScope(1, &scanStats{logger: slog.Default()}, nil); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	check := func(books, audio, video int) {
		t.Helper()
		var counts struct{ LibraryCounts, AudioCounts, VideoCounts map[int64]int }
		raw := aiRequest(t, s, "admin", "GET", "catalog?view=meta&audioCounts=1", nil, 200)
		if json.Unmarshal([]byte(raw), &counts) != nil || counts.LibraryCounts[1] != books || counts.AudioCounts[1] != audio || counts.VideoCounts[1] != video {
			t.Fatal(raw)
		}
	}
	func() {
		s.scanMu.Lock()
		defer s.scanMu.Unlock()
		aiRequest(t, s, "admin", "POST", "library", Library{ID: 1, Name: "one", Directory: root, Kind: "video"}, 200)
		check(1, 1, 0)
		aiRequest(t, s, "admin", "POST", "tasks", map[string]any{"ID": 1, "Action": "cancel"}, 200)
		if err := s.restoreBookIndex(); err != nil {
			t.Fatal(err)
		}
		check(1, 1, 0)
	}()
	scan()
	check(0, 0, 1)
}
