package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func (s *Server) indexBooks(books map[string]Book) error {
	ctx := context.Background()
	plan, err := s.prepareScan(ctx, books, 0)
	if err != nil {
		return err
	}
	return s.commitScan(ctx, plan, books, 0, nil, nil)
}

func TestLibraryMediaCountsAndSingleScanOnly(t *testing.T) {
	s := aiFixture(t)
	root := t.TempDir()
	s.state.Libraries[0].Directory = root
	s.state.Libraries[0].Formats = []string{"txt", "md", "mp4", "webm", "mp3"}
	for _, name := range []string{"one.txt", "one.md", "one.mp4", "video.webm", "track.mp3"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("example"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.scanScope(1, &scanStats{logger: slog.Default()}, nil); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		var counts struct{ LibraryCounts, AudioCounts, VideoCounts map[int64]int }
		raw := aiRequest(t, s, "admin", "GET", "catalog?view=meta&audioCounts=1", nil, 200)
		if json.Unmarshal([]byte(raw), &counts) != nil || counts.LibraryCounts[1] != 1 || counts.AudioCounts[1] != 1 || counts.VideoCounts[1] != 2 {
			t.Fatal(raw)
		}
		if err := s.restoreBookIndex(); err != nil {
			t.Fatal(err)
		}
	}
	aiRequest(t, s, "admin", "POST", "scan", nil, 404)
	aiRequest(t, s, "admin", "POST", "library/scan", map[string]int{"ID": 0}, 400)
	aiRequest(t, s, "admin", "DELETE", "library", map[string]int{"ID": 1}, 200)
	if len(s.tasks) != 0 {
		t.Fatal("deleting a library enqueued a scan")
	}
}

func TestScanCountsBeforeProcessing(t *testing.T) {
	s := aiFixture(t)
	root := t.TempDir()
	s.state.Libraries[0].Directory = root
	s.state.Libraries[0].Formats = []string{"txt", "mp4", "mp3"}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("ignore.pdf")
	write("ignore.xyz")
	empty := &scanStats{logger: slog.Default()}
	if err := s.scanScope(1, empty, nil); err != nil || !empty.filesCounted || empty.fileTotal != 0 || empty.fileIndex != 0 {
		t.Fatal(err, empty)
	}
	write("a.TXT")
	write("sub/b.mp3")
	write("sub/c.mp4")
	stats := &scanStats{logger: slog.Default()}
	var seen []string
	err := s.scanScope(1, stats, func(library, name string) {
		if !stats.filesCounted {
			if name != "" {
				t.Fatal("processing before count")
			}
			return
		}
		if stats.fileTotal != 3 {
			t.Fatalf("unexpected file count %d", stats.fileTotal)
		}
		if stats.fileIndex == 0 {
			write("later.txt")
		}
		if name != "" {
			seen = append(seen, name)
			if stats.fileIndex != len(seen) {
				t.Fatalf("wrong index for %q: %d", name, stats.fileIndex)
			}
		}
	})
	if err != nil || !slices.Equal(seen, []string{"a", "b", "c"}) || len(s.books) != 2 {
		t.Fatal(err, seen, len(s.books))
	}
	// A disappeared file must not cause a partial index to replace the published one.
	stats = &scanStats{logger: slog.Default()}
	err = s.scanScope(1, stats, func(library, name string) {
		if stats.filesCounted && stats.fileIndex == 0 {
			if err := os.Remove(filepath.Join(root, "a.TXT")); err != nil {
				t.Fatal(err)
			}
		}
	})
	if err == nil || stats.fileTotal != 4 || stats.fileIndex != 1 || len(s.home[1].editions["a"]) != 1 {
		t.Fatal(err, stats)
	}
	if !strings.Contains(err.Error(), "a.TXT") || !strings.Contains(err.Error(), "路径已不存在") || strings.Contains(err.Error(), root) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stats = &scanStats{logger: slog.Default(), ctx: ctx}
	err = s.scanScope(1, stats, func(library, name string) { cancel() })
	if err != context.Canceled || stats.filesCounted || stats.fileIndex != 0 {
		t.Fatal(err, stats)
	}
}

func TestCancelScanTasks(t *testing.T) {
	s := aiFixture(t)
	s.state.Libraries[0].Directory = t.TempDir()
	s.state.Libraries = append(s.state.Libraries, Library{ID: 2, Directory: t.TempDir(), Name: "second"})
	cancel := func(session string, id, status int) {
		t.Helper()
		aiRequest(t, s, session, "POST", "tasks", map[string]any{"Action": "cancel", "ID": id}, status)
	}
	wait := func(index int, status string) BackgroundTask {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			s.taskMu.Lock()
			task := s.tasks[index]
			s.taskMu.Unlock()
			if task.Status == status {
				return task
			}
			if time.Now().After(deadline) {
				t.Fatalf("want %s, got %+v", status, task)
			}
			time.Sleep(time.Millisecond)
		}
	}
	// Hold the writer so the first scan is running and the second stays queued.
	func() {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		aiRequest(t, s, "admin", "POST", "library/scan", map[string]int{"ID": 1}, 200)
		wait(0, "running")
		aiRequest(t, s, "admin", "POST", "library/scan", map[string]int{"ID": 1}, 409)
		aiRequest(t, s, "admin", "POST", "library/scan", map[string]int{"ID": 2}, 200)
		wait(1, "queued")
		cancel("reader", 1, 403)
		cancel("admin", 42, 404)
		cancel("admin", 2, 200)
		if task := wait(1, "canceled"); task.Started != nil || task.Finished == nil {
			t.Fatal(task)
		}
		cancel("admin", 2, 409)
		cancel("admin", 1, 200)
		wait(0, "canceling")
		if !s.scanInProgress() {
			t.Fatal("cancellation not yet acknowledged")
		}
	}()
	if task := wait(0, "canceled"); task.Error != "" || task.Finished == nil || task.Started == nil {
		t.Fatal(task)
	}
	if s.scanInProgress() || s.completedScans != 0 {
		t.Fatal("canceled scans must not count as completed")
	}
	cancel("admin", 1, 409)
}

func TestCanceledScanRollsBackIndex(t *testing.T) {
	s := aiFixture(t)
	root := t.TempDir()
	s.state.Libraries[0].Directory = root
	s.state.Libraries[0].Formats = []string{"txt", "mp3", "mp4"}
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte("example"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("original.txt")
	if err := s.scanScope(1, &scanStats{logger: slog.Default()}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "original.txt")); err != nil {
		t.Fatal(err)
	}
	write("new.mp4")
	write("new.mp3")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stats := scanStats{logger: slog.Default(), ctx: ctx, beforeCommit: func() error {
		cancel()
		return ctx.Err()
	}}
	if err := s.scanScope(1, &stats, nil); err != context.Canceled {
		t.Fatal(err)
	}
	if s.home[1].bookCount != 1 || s.home[1].videoCount != 0 {
		t.Fatal("partial in-memory index")
	}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	var tracks int
	if err := s.db.QueryRow("SELECT count(*) FROM audio_tracks").Scan(&tracks); err != nil || tracks != 0 || len(s.books) != 1 || len(s.home[1].editions["original"]) != 1 {
		t.Fatal("partial database index", err, tracks, s.books)
	}
}

func TestScanReadError(t *testing.T) {
	for _, tc := range []struct {
		rel  string
		err  error
		want string
	}{
		{"sub/books", os.ErrPermission, "权限不足"},
		{"sub/book.txt", nil, "文件类型已改变"},
		{"../private", os.ErrPermission, "部分目录或文件"},
	} {
		err := tc.err
		if err != nil {
			err = &os.PathError{Op: "open", Path: "/private/data", Err: err}
		}
		msg := scanReadError(tc.rel, err).Error()
		if !strings.Contains(msg, tc.want) || strings.Contains(msg, "private") || !strings.Contains(msg, "已保留上次扫描结果") || (filepath.IsLocal(tc.rel) && !strings.Contains(msg, tc.rel)) {
			t.Fatal(msg)
		}
	}
}
