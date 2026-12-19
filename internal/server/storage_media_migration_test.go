package server

import (
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestRetireAudiobooksOnUpgrade(t *testing.T) {
	dir, mediaDir := t.TempDir(), t.TempDir()
	db, err := openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"song.mp3", "old.M4B", "unselected.txt"} {
		if err := os.WriteFile(filepath.Join(mediaDir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.Exec(`
 INSERT INTO libraries(id,public_key,name,directory,kind,formats,sequence) VALUES
 (1,'old','old','/old','audiobook','mp3',1),(2,'mix','mix',?,'mixed','m4b,mp3',2),
 (3,'music','music','/music','music','m4a,m4b,mp3',3),(4,'only','only','/only','mixed','M4B',4);
 INSERT INTO readers(id,public_key) VALUES(1,'r');
 INSERT INTO users(id,username,source,password_hash,disabled) VALUES(1,'r','local','',0);
 INSERT INTO grants(reader_id,library_id) VALUES(1,1),(1,2),(1,4);
 INSERT INTO lists VALUES(1,1,'saved');
 INSERT INTO tags VALUES(1,1,'tag');
 INSERT INTO audio_tracks(id,library_id,path,stamp,kind,title,artist,album,genre,folder,disc,track,sort_key,search_text,modified,cover,artwork) VALUES
 (1,1,'old.mp3','','audiobook','old','','','','',1,1,'','',1,'','shared'),
 (2,2,'song.mp3','','music','song','','','','',1,1,'','',1,'','shared'),
 (3,2,'old.M4B','','audiobook','old','','','','',1,1,'','',1,'','old'),
 (4,3,'old.M4B/#001.M4B','','music','old','','','','',1,1,'','',1,'','old');
 UPDATE audio_tracks SET active=0,source='old.M4B' WHERE id=4;
 INSERT INTO audio_playback(reader_id,track_id,position,duration,updated) SELECT 1,id,15.5,60,1 FROM audio_tracks;
 INSERT INTO audio_favorites SELECT 1,id,20 FROM audio_tracks;
 INSERT INTO audio_tags SELECT 1,id FROM audio_tracks;
 INSERT INTO audio_covers VALUES('shared',X'01'),('old',X'02');
 PRAGMA user_version=20;`, mediaDir)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err = openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	state, err := loadSettings(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Libraries) != 2 || state.Libraries[0].ID != 2 || !slices.Equal(state.Libraries[0].Formats, []string{"mp3"}) ||
		state.Libraries[1].ID != 3 || !slices.Equal(state.Libraries[1].Formats, audioFormats) ||
		!slices.Equal(state.Users["r"].LibraryIDs, []int64{2}) {
		t.Fatal(state.Libraries, state.Users["r"].LibraryIDs)
	}
	check := func(db *sql.DB, query string, want int) {
		t.Helper()
		var got int
		if err := db.QueryRow(query).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d, want %d, err %v", query, got, want, err)
		}
	}
	check(db, "PRAGMA user_version", 23)
	check(db, "SELECT count(*) FROM pragma_foreign_key_check", 0)
	check(db, "SELECT count(*) FROM libraries WHERE instr(lower(formats),'m4b')>0", 0)
	check(db, "SELECT count(*) FROM audio_covers WHERE hash='shared'", 1)
	check(db, "SELECT count(*) FROM audio_covers WHERE hash='old'", 0)
	s := &Server{db: db, state: state, sessions: map[string]Session{"admin": {Admin: true, readerID: "r", Expires: time.Now().Add(time.Hour)}}}
	aiRequest(t, s, "admin", "GET", "audio/file?id=1", nil, 404)
	aiRequest(t, s, "admin", "GET", "audio/cover?id=3", nil, 404)
	aiRequest(t, s, "admin", "POST", "audio/progress?id=3", map[string]int{"Position": 1, "Duration": 5}, 404)
	aiRequest(t, s, "admin", "POST", "library/scan", map[string]int{"ID": 1}, 404)
	if err := s.scanScope(2, &scanStats{logger: slog.Default()}, nil); err != nil {
		t.Fatal(err)
	}
	if len(s.books) != 0 {
		t.Fatal("mixed library expanded to other formats")
	}
	for _, table := range []string{"audio_tracks", "audio_playback", "audio_favorites", "audio_tags"} {
		check(db, "SELECT count(*) FROM "+table, 1)
	}
	check(db, "SELECT count(*) FROM audio_playback WHERE track_id=2 AND position=15.5", 1)
	if data, err := os.ReadFile(filepath.Join(mediaDir, "old.M4B")); err != nil || string(data) != "old.M4B" {
		t.Fatal("media file changed", err)
	}
	if err := backupBeforeMediaRemoval(db, dir); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "state-before-v21-*.sqlite"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	backup, err := sql.Open("sqlite", files[0])
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	check(backup, "PRAGMA user_version", 20)
	check(backup, "SELECT count(*) FROM libraries", 4)
	check(backup, "SELECT count(*) FROM audio_playback", 4)
}

func TestRejectRetiredLibrary(t *testing.T) {
	s := aiFixture(t)
	for _, id := range []int64{0, 1} {
		lib := Library{ID: id, Name: "old", Directory: t.TempDir(), Kind: "audiobook"}
		aiRequest(t, s, "admin", "POST", "library", lib, 400)
		lib.Kind, lib.Formats = "mixed", []string{"M4B"}
		aiRequest(t, s, "admin", "POST", "library", lib, 400)
	}
	if len(s.state.Libraries) != 1 || s.state.Libraries[0].Name != "one" {
		t.Fatal(s.state.Libraries)
	}
}

func TestMediaRemovalRollsBackOnFailure(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO libraries(id,public_key,name,directory,kind,formats,sequence)
 VALUES(1,'mixed','mixed','/mixed','mixed','mp3,m4b',1),(2,'old','old','/old','audiobook','mp3',2);
 CREATE TRIGGER fail_removal BEFORE DELETE ON libraries BEGIN SELECT RAISE(ABORT,'interrupted'); END;
 PRAGMA user_version=20;`)
	if err != nil {
		t.Fatal(err)
	}
	if err := backupBeforeMediaRemoval(db, filepath.Join(dir, "missing")); err == nil {
		t.Fatal("backup to a missing directory succeeded")
	}
	if err := initializeStorage(db); err == nil {
		t.Fatal("expected migration to fail")
	}
	var version, count int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 20 {
		t.Fatal(version, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM libraries WHERE kind='audiobook' OR formats='mp3,m4b'").Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}
