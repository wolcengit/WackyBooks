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

func TestIgnoreTemporaryLibraryDirectories(t *testing.T) {
	for _, operation := range []string{"scan", "check"} {
		t.Run(operation, func(t *testing.T) {
			s := aiFixture(t)
			lib := &s.state.Libraries[0]
			lib.Directory = filepath.Join(t.TempDir(), "@library")
			lib.Formats = []string{"txt", "mp4", "mp3"}

			// Simulate an older index that included temporary directories.
			books := map[string]Book{}
			audio := &audioScan{}
			paths := []string{".keep.txt", "a.b@c/@keep.mp3", ".cache/sub/book.txt", "a.b@c/@eaDir/video.mp4", "a.b@c/@eaDir/sub/track.mp3"}
			for _, name := range paths {
				file := filepath.Join(lib.Directory, name)
				if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte("test"), 0600); err != nil {
					t.Fatal(err)
				}
				if fileFormat(name) == "mp3" {
					audio.changed = append(audio.changed, audioEntry{path: name, kind: "music"})
				} else {
					books[bookKey(lib.key, filepath.FromSlash(name))] = Book{Library: lib.ID, Path: name, Format: fileFormat(name)}
				}
			}
			plan, err := s.prepareScan(t.Context(), books, lib.ID)
			if err != nil {
				t.Fatal(err)
			}
			plan.directories = []string{".cache", ".cache/sub", "a.b@c", "a.b@c/@eaDir", "a.b@c/@eaDir/sub"}
			if err := s.commitScan(t.Context(), plan, books, lib.ID, audio, nil); err != nil {
				t.Fatal(err)
			}

			stats := &scanStats{logger: slog.Default()}
			if operation == "scan" {
				if err := s.scanScope(lib.ID, stats, nil); err != nil {
					t.Fatal(err)
				}
				if stats.fileTotal != 2 || stats.fileIndex != 2 {
					t.Fatalf("unexpected scan progress: %d/%d", stats.fileIndex, stats.fileTotal)
				}
			} else {
				if err := s.checkAvailability(lib.ID, stats, nil); err != nil {
					t.Fatal(err)
				}
				if stats.removedBooks != 2 || stats.removedTracks != 1 || stats.removedDirectories != 4 {
					t.Fatalf("removed books=%d tracks=%d dirs=%d", stats.removedBooks, stats.removedTracks, stats.removedDirectories)
				}
			}
			if !slices.Equal(s.directories[lib.ID], []string{"a.b@c"}) || len(s.books) != 1 {
				t.Fatal(s.directories, s.books)
			}
			var track string
			if err := s.db.QueryRow("SELECT group_concat(path) FROM audio_tracks WHERE active=1").Scan(&track); err != nil || track != "a.b@c/@keep.mp3" {
				t.Fatal(err, track)
			}
			if err := s.restoreBookIndex(); err != nil || len(s.books) != 1 || len(s.home[lib.ID].editions[".keep"]) != 1 {
				t.Fatal(err, s.books)
			}
			for _, name := range paths {
				if _, err := os.Stat(filepath.Join(lib.Directory, name)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
