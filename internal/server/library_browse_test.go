package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func TestLibraryDirectoryBrowsing(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"目录1/目录11/子目录", "目录1/目录11/空目录", "目录1/仅音频"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	const folder = "目录1/目录11"
	for _, file := range []string{"根.mp3", "目录1/仅音频/独立.mp3", folder + "/子目录/下层.mp3", folder + "/子目录/下层.txt",
		folder + "/作品.txt", folder + "/作品.epub", folder + "/漫画.cbz", folder + "/视频.mp4", folder + "/图片.png",
		folder + "/文档.md", folder + "/01.mp3", folder + "/02.mp3"} {
		if err := os.WriteFile(filepath.Join(root, file), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	kinds := []string{"mixed", "books", "comics", "music", "video", "images"}
	for i, kind := range kinds {
		if _, err := db.Exec(`INSERT INTO libraries(id,public_key,name,directory,kind,formats,sequence)
 VALUES(?,?,?,?,?,'txt,epub,cbz,mp3,mp4,png,md',?)`, i+1, kind, kind, root, kind, i); err != nil {
			t.Fatal(err)
		}
	}
	state, err := loadSettings(db)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{db: db, state: state}
	for _, lib := range state.Libraries {
		if err := s.scanScope(lib.ID, &scanStats{logger: slog.Default()}, nil); err != nil {
			t.Fatal(err)
		}
	}
	type listing struct {
		Books       []shelfBook
		Browse      browsePage
		Directories map[int64][]string
	}
	get := func(session Session, id int64, name string, page int) listing {
		t.Helper()
		params := url.Values{"view": {"library"}, "library": {strconv.FormatInt(id, 10)}, "name": {name}, "page": {strconv.Itoa(page)}}
		w := httptest.NewRecorder()
		s.catalog(w, httptest.NewRequest("GET", "/api/catalog?"+params.Encode(), nil), session)
		var result listing
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return result
	}
	admin := Session{Admin: true}
	for _, lib := range state.Libraries {
		got := get(admin, lib.ID, folder, 1)
		var formats []string
		for _, b := range got.Books {
			formats = append(formats, b.Format)
		}
		for _, track := range got.Browse.Tracks {
			formats = append(formats, track.Format)
			if track.Library != lib.ID || track.Kind != "music" || (track.Title != "01" && track.Title != "02") {
				t.Fatal(track)
			}
		}
		slices.Sort(formats)
		want := map[string][]string{
			"mixed": {"cbz", "epub", "md", "mp3", "mp3", "mp4", "png", "txt"}, "music": {"mp3", "mp3"},
			"books": {"epub", "txt"}, "comics": {"cbz"}, "video": {"mp4"}, "images": {"png"},
		}
		if !slices.Equal(formats, want[lib.Kind]) || !slices.Contains(got.Directories[lib.ID], folder+"/空目录") {
			t.Fatalf("%s: formats %v, dirs %v", lib.Kind, formats, got.Directories)
		}
	}
	if got := get(admin, 4, "", 1); len(got.Browse.Tracks) != 1 || got.Browse.Tracks[0].Title != "根" {
		t.Fatal(got)
	}
	if got := get(Session{}, 1, folder, 1); len(got.Books)+len(got.Browse.Tracks)+len(got.Directories) != 0 {
		t.Fatal("library not granted", got)
	}
	// Five works (two editions of one) and two tracks across three pages.
	s.state.BooksPerPage = 3
	second, last := get(admin, 1, folder, 2), get(admin, 1, folder, 3)
	if second.Browse.Pages != 3 || len(second.Browse.Tracks) != 1 || last.Browse.Page != 3 || len(last.Books) != 0 ||
		len(last.Browse.Tracks) != 1 || second.Browse.Tracks[0].ID == last.Browse.Tracks[0].ID {
		t.Fatal(second, last)
	}

	if err := os.Remove(filepath.Join(root, folder, "空目录")); err != nil {
		t.Fatal(err)
	}
	if err := s.scanScope(4, &scanStats{logger: slog.Default(), beforeCommit: func() error { return context.Canceled }}, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	restart := func() {
		t.Helper()
		s = &Server{db: db, state: state}
		if err := s.restoreBookIndex(); err != nil {
			t.Fatal(err)
		}
	}
	restart()
	for _, lib := range state.Libraries {
		if !slices.Contains(s.directories[lib.ID], folder+"/空目录") || !slices.Contains(s.directories[lib.ID], "目录1/仅音频") {
			t.Fatal(lib.Kind, s.directories[lib.ID])
		}
	}
	if err := s.checkAvailability(4, &scanStats{logger: slog.Default()}, nil); err != nil {
		t.Fatal(err)
	}
	restart()
	if slices.Contains(s.directories[4], folder+"/空目录") || !slices.Contains(s.directories[1], folder+"/空目录") {
		t.Fatal(s.directories)
	}
	// Version 21 had only file records. Rebuild all parent paths without a disk scan.
	if _, err := db.Exec("DROP TABLE library_directories; PRAGMA user_version=21"); err != nil {
		t.Fatal(err)
	}
	if err := initializeStorage(db); err != nil {
		t.Fatal(err)
	}
	restart()
	for _, id := range []int64{1, 4} {
		if !slices.Equal(s.directories[id], []string{"目录1", "目录1/仅音频", folder, folder + "/子目录"}) || len(get(admin, id, folder, 1).Browse.Tracks) != 2 {
			t.Fatal(id, s.directories[id])
		}
	}
}
