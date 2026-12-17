package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMediaCollections(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an existing v12 library, including colliding book and track IDs.
	_, err = db.Exec(`DROP TABLE audio_tags; DROP TABLE audio_favorites; PRAGMA user_version=12;
 INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(1,'one','one','/one',1),(2,'two','two','/two',2);
 INSERT INTO readers(id,public_key) VALUES(1,'owner'),(2,'other');
 INSERT INTO users(id,username,source,password_hash,disabled) VALUES(1,'owner','local','',0),(2,'other','local','',0);
 INSERT INTO grants(reader_id,library_id) VALUES(1,1),(2,1);
 INSERT INTO books(id,public_key,library_id,active,format) VALUES(1,'video',1,1,'mp4');
 INSERT INTO audio_tracks(id,library_id,path,stamp,kind,title,artist,album,genre,folder,disc,track,sort_key,search_text,modified,cover,artwork) VALUES
 (1,1,'a.mp3','','music','A','artist','album','','.',1,1,'','',1,'',''),
 (2,1,'b.m4a','','music','B','artist','album','','.',1,2,'','',1,'',''),
 (3,2,'c.mp3','','music','C','private','hidden','','.',1,3,'','',1,'','');`)
	if err != nil {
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
	state.BooksPerPage = 2
	expiry := time.Now().Add(time.Hour)
	s := &Server{db: db, state: state, sessions: map[string]Session{
		"owner": {readerID: "owner", Expires: expiry}, "other": {readerID: "other", Expires: expiry},
		"admin": {readerID: "owner", Admin: true, Expires: expiry},
	}, books: map[int64]Book{1: {ID: 1, Library: 1, Path: "one.mp4", Format: "mp4", Metadata: Metadata{Title: "one"}}}}
	s.rebuildHome(0)
	type input = map[string]any
	post := func(path string, body input, status int) string {
		t.Helper()
		return aiRequest(t, s, "owner", "POST", path+"?delta=1", body, status)
	}
	get := func(path string) string {
		t.Helper()
		return aiRequest(t, s, "owner", "GET", path, nil, 200)
	}
	const list = "我的收藏"
	toggle := func(id int, status int) {
		t.Helper()
		post("list", input{"action": "toggle", "name": list, "track": id}, status)
	}
	assign := func(id int, value bool, status int) {
		t.Helper()
		post("tags", input{"action": "assign", "id": 1, "track": id, "assigned": value}, status)
	}
	const associations = "audio?view=collections&ids=1,2,3"
	assertTracks := func(path string, ids ...int64) {
		t.Helper()
		var data struct {
			Lists map[string][]int64
			Tags  []tag
		}
		raw := get(path)
		if json.Unmarshal([]byte(raw), &data) != nil || len(data.Tags) != 1 || !slices.Equal(data.Tags[0].Books, ids) || !slices.Equal(data.Lists[list], ids) {
			t.Fatalf("%s: %s", path, raw)
		}
	}
	toggle(3, 404)
	post("tags", input{"action": "create", "name": "private", "track": 3}, 404)
	post("list", input{"action": "toggle", "name": list, "track": 1, "book": 1}, 400)
	post("tags", input{"action": "create", "name": "旅途", "track": 1}, 200)
	toggle(1, 200)
	assertTracks(associations, 1)
	assertTracks("catalog?view=video")
	toggle(2, 200)
	assign(2, true, 200)
	assertTracks("audio?view=collections&ids=2", 2)
	assertTracks(associations, 1, 2)
	if raw := aiRequest(t, s, "other", "GET", associations, nil, 200); strings.Contains(raw, "旅途") || strings.Contains(raw, "[1") {
		t.Fatal(raw)
	}
	aiRequest(t, s, "other", "POST", "tags?delta=1", input{"action": "assign", "id": 1, "track": 1, "assigned": true}, 404)
	post("list", input{"action": "toggle", "name": list, "book": 1}, 200)
	post("tags", input{"action": "assign", "id": 1, "book": 1, "assigned": true}, 200)
	for _, view := range []string{"video", "read&name=1", "library&library=1", "publishers", "authors"} {
		assertTracks("catalog?view="+view, 1)
	}
	assertTracks("catalog?view=series")
	if raw := aiRequest(t, s, "admin", "GET", "library/groups?kind=tags", nil, 200); !strings.Contains(raw, `"Count":3`) {
		t.Fatal(raw)
	}
	for _, view := range []string{"favorites", "tags&name=1"} {
		for _, next := range []string{"", "&page=2&list:我的收藏=2"} {
			raw := get("catalog?view=" + view + next)
			var data struct {
				FavoritePages map[string]personalPage
				TagPage       personalPage
			}
			if err := json.Unmarshal([]byte(raw), &data); err != nil {
				t.Fatal(err, raw)
			}
			p := data.TagPage
			if view == "favorites" {
				p = data.FavoritePages[list]
			}
			if p.Pages != 2 || len(p.Tracks) != 1 || p.Tracks[0].ID != int64(p.Page) || len(p.IDs) != 2-p.Page || (p.Tracks[0].Added != nil) != (view == "favorites") {
				t.Fatal(raw)
			}
		}
	}
	if _, err = db.Exec("UPDATE audio_tracks SET active=0 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	assertTracks(associations, 2)
	toggle(1, 404)
	assign(1, false, 404)
	if raw := get("catalog?view=favorites"); strings.Contains(raw, `"Title":"A"`) || !strings.Contains(raw, `"Title":"B"`) {
		t.Fatal(raw)
	}
	if _, err = db.Exec("UPDATE audio_tracks SET active=1 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	assertTracks(associations, 1, 2)
	if _, err = db.Exec("DELETE FROM grants WHERE reader_id=1"); err != nil {
		t.Fatal(err)
	}
	assertTracks(associations)
	toggle(1, 404)
	if raw := get("catalog?view=tags&name=1"); strings.Contains(raw, `"tracks"`) {
		t.Fatal(raw)
	}
	if _, err = db.Exec("INSERT INTO grants(reader_id,library_id) VALUES(1,1)"); err != nil {
		t.Fatal(err)
	}
	toggle(1, 200)
	assign(1, false, 200)
	assertTracks(associations, 2)
	assertTracks("catalog?view=video", 1)
	post("list", input{"action": "delete", "name": list}, 200)
	post("tags", input{"action": "delete", "id": 1}, 200)
	var n int
	if err := db.QueryRow("SELECT (SELECT count(*) FROM audio_tags)+(SELECT count(*) FROM audio_favorites)").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}
