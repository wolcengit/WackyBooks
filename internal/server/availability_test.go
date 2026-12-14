package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestAvailabilityTask(t *testing.T) {
	s := aiFixture(t)
	root := t.TempDir()
	s.state.Libraries[0].Directory = root
	s.state.Libraries[0].Formats = []string{"txt", "mp3"}
	for _, dir := range []string{"empty", "gone"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"keep.txt", "keep.mp3", "gone/book.txt", "gone/track.mp3"} {
		write(name)
	}
	scan := func() {
		t.Helper()
		if err := s.scanScope(1, &scanStats{logger: slog.Default()}, nil); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	id := s.home[1].editions["gone/book"][0]
	aiRequest(t, s, "admin", "POST", "reading", map[string]any{"ID": id, "Position": 7}, 200)
	if err := os.RemoveAll(filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	write("new.txt")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := s.checkAvailability(1, &scanStats{ctx: ctx}, func(_, name string) {
		if name != "" {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || len(s.books) != 2 || len(s.directories[1]) != 2 {
		t.Fatal(err, s.books, s.directories)
	}

	offline := filepath.Join(t.TempDir(), "offline")
	if err := os.Rename(root, offline); err != nil {
		t.Fatal(err)
	}
	if err := s.checkAvailability(1, &scanStats{}, nil); !errors.Is(err, errLibraryUnavailable) || len(s.books) != 2 {
		t.Fatal(err, s.books)
	}
	if err := os.Rename(offline, root); err != nil {
		t.Fatal(err)
	}
	body := map[string]int{"ID": 1}
	aiRequest(t, s, "reader", "POST", "library/check", body, 403)
	func() {
		s.scanMu.Lock()
		defer s.scanMu.Unlock()
		aiRequest(t, s, "admin", "POST", "library/check", body, 200)
		aiRequest(t, s, "admin", "POST", "library/check", body, 409)
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var tasks []BackgroundTask
		raw := aiRequest(t, s, "admin", "GET", "tasks", nil, 200)
		if err := json.Unmarshal([]byte(raw), &tasks); err != nil || len(tasks) != 1 {
			t.Fatal(err, raw)
		}
		task := tasks[0]
		if !task.active() {
			if task.Status != "completed" || task.Type != availabilityTask || task.RemovedBooks != 1 ||
				task.RemovedDirectories != 1 || task.RemovedTracks != 1 || task.FileIndex != 6 || task.FileTotal != 6 {
				t.Fatal(task)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(task)
		}
		time.Sleep(time.Millisecond)
	}
	if !slices.Equal(s.directories[1], []string{"empty"}) || len(s.home[1].editions["keep"]) != 1 || len(s.books) != 1 {
		t.Fatal(s.directories, s.books)
	}
	var path string
	if err := s.db.QueryRow("SELECT group_concat(path) FROM audio_tracks WHERE active=1").Scan(&path); err != nil || path != "keep.mp3" {
		t.Fatal(err, path)
	}
	if err := s.restoreBookIndex(); err != nil || len(s.books) != 1 {
		t.Fatal(err, s.books)
	}
	if err := os.Mkdir(filepath.Join(root, "gone"), 0700); err != nil {
		t.Fatal(err)
	}
	write("gone/book.txt")
	scan()
	var position int
	if err := s.db.QueryRow("SELECT position FROM reading WHERE book_id=?", id).Scan(&position); err != nil || position != 7 || s.books[id].Path != "gone/book.txt" {
		t.Fatal(err, position, s.books[id])
	}
}
