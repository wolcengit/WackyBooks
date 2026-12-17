package server

import (
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMediaLibraryFormats(t *testing.T) {
	seen := map[string]string{}
	for kind, formats := range libraryFormats {
		for _, f := range formats {
			if seen[f] != "" || !slices.Contains(filterLibraryFormats(formats), f) {
				t.Fatalf("invalid or duplicate %s in %s", f, kind)
			}
			seen[f] = kind
		}
	}
	if seen["cbz"] != "comics" || seen["txt"] != "books" || seen["md"] != "" || seen["jpg"] != "images" || seen["mp3"] != "music" || seen["mp4"] != "video" {
		t.Fatal(seen)
	}
}

func TestMediaGroups(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO libraries(id,public_key,name,directory,formats,sequence) VALUES(1,'k','test',?,'png,json,mp4',0)", dir); err != nil {
		t.Fatal(err)
	}
	state, err := loadSettings(db)
	if err != nil {
		t.Fatal(err)
	}
	s := Server{state: state, db: db}
	for name, data := range map[string]string{"photo.png": "", "photo.json": `{"Date":"2025-04-02","Region":"浙江","Device":"A"}`, "movie.mp4": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.scanScope(1, &scanStats{logger: slog.Default()}, nil); err != nil {
		t.Fatal(err)
	}
	if len(s.books) != 2 {
		t.Fatalf("unexpected sidecar handling: %v", s.books)
	}
	for query, want := range map[string]string{"images&tab=time": "2025-04", "images&tab=device": "A", "images&tab=region": "浙江", "video&tab=folder": "."} {
		w := httptest.NewRecorder()
		s.catalog(w, httptest.NewRequest("GET", "/api/catalog?view="+query, nil), Session{Admin: true})
		var result struct{ MediaGroups []mediaGroup }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || len(result.MediaGroups) != 1 || result.MediaGroups[0].Name != want || result.MediaGroups[0].Count != 1 {
			t.Fatal(query, w.Body.String())
		}
	}
}

func TestMediaPageTotals(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO libraries(id,public_key,name,directory,formats,sequence) VALUES(1,'k','test',?,'mp4',0)", dir); err != nil {
		t.Fatal(err)
	}
	state, err := loadSettings(db)
	if err != nil {
		t.Fatal(err)
	}
	state.PageSizes.Video = 1
	s := Server{state: state, db: db}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"movie1.mp4", "movie2.mp4", "sub/other.mp4"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.scanScope(1, &scanStats{logger: slog.Default()}, nil); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{"all": 3, "all&q=movie": 2, "folder": 2, "folder&group=1/.": 2} {
		w := httptest.NewRecorder()
		s.catalog(w, httptest.NewRequest("GET", "/api/catalog?view=video&page=2&tab="+query, nil), Session{Admin: true})
		var result struct {
			MediaTotal  int
			More        bool
			Books       []shelfBook
			MediaGroups []mediaGroup
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.MediaTotal != want || result.More != (want > 2) || len(result.Books)+len(result.MediaGroups) != 1 {
			t.Fatal(query, w.Body.String())
		}
	}
}
