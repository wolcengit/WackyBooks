package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestProgressHandoff(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Reconstruct the previous schema, including a previous reader's position.
	_, err = db.Exec(`INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(1,'a','a','/a',0);
 INSERT INTO books(id,public_key,library_id,active) VALUES(1,'b',1,1);
 INSERT INTO readers(id,public_key) VALUES(1,'');
 INSERT INTO reading(reader_id,book_id,position,opened_ms,duration_ms) VALUES(1,1,4,50,900);
 INSERT INTO audio_tracks(id,library_id,path,stamp,kind,title,artist,album,genre,folder,disc,track,sort_key,search_text,modified,cover,artwork)
 VALUES(1,1,'a.mp3','a','music','A','','','','',1,1,'','',1,'','');
 DROP TABLE reading_receipts;
 ALTER TABLE reading DROP COLUMN revision; ALTER TABLE reading DROP COLUMN mutation;
 ALTER TABLE reading DROP COLUMN content_version; ALTER TABLE reading DROP COLUMN locator;
 ALTER TABLE audio_playback DROP COLUMN revision; ALTER TABLE audio_playback DROP COLUMN mutation;
 ALTER TABLE audio_playback DROP COLUMN content_version;
 PRAGMA user_version=22;`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	admin := Session{Admin: true, Expires: time.Now().Add(time.Hour)}
	s := &Server{db: db, books: map[int64]Book{1: {Library: 1, Pages: 100}}, sessions: map[string]Session{"a": admin, "b": {readerID: "b", Expires: admin.Expires}}}
	call := func(who, path string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != nil {
			method = "POST"
		}
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		if len(who) == 1 {
			r.AddCookie(&http.Cookie{Name: "wacky_session", Value: who})
		} else {
			r.Header.Set("Authorization", "Bearer "+who)
		}
		w := httptest.NewRecorder()
		s.api(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w
	}
	read := func(kind string) progressRecord {
		var p progressRecord
		if err := json.Unmarshal(call("a", "/api/progress?kind="+kind+"&id=1", nil, 200).Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	s.sessions["second"] = admin
	var devices []struct {
		ID      string
		Current bool
	}
	if err := json.Unmarshal(call("a", "/api/devices", nil, 200).Body.Bytes(), &devices); err != nil || len(devices) != 2 {
		t.Fatal(err, devices)
	}
	for _, d := range devices {
		if !d.Current {
			call("b", "/api/devices", map[string]string{"ID": d.ID}, 200)
			if _, ok := s.sessions["second"]; !ok {
				t.Fatal("removed another reader session")
			}
			call("a", "/api/devices", map[string]string{"ID": d.ID}, 200)
		}
	}
	if _, ok := s.sessions["second"]; ok {
		t.Fatal("revocation failed")
	}
	p := read("book")
	if p.Revision != 1 || p.DurationMS != 900 || p.Position != 4 {
		t.Fatal(p)
	}
	call("b", "/api/progress?kind=book&id=1", nil, 404)
	const path = "/api/reading?sync=1"
	in := progressWrite{ID: 1, Position: 36, BaseRevision: &p.Revision, ContentVersion: p.ContentVersion, ReaderKey: progressKey(admin), MutationID: "phone-001", Device: "Android", Locator: &location{V: 1, Ratio: 0.4, Text: &textPosition{Offset: 502, Fingerprint: 2390415068}}}
	call("a", path, in, 200)
	call("a", path, in, 200)
	in.MutationID = "desktop-01"
	in.Position = 12
	call("a", path, in, 409)
	p = read("book")
	if p.Device != "Android" || p.Revision != 2 || p.Position != 36 || p.Locator.Ratio != 0.4 || p.Locator.Text == nil || *p.Locator.Text != *in.Locator.Text {
		t.Fatal(p)
	}
	const notePath = "/api/annotations?id=1"
	note := annotation{UID: "bookmark-001", ContentVersion: p.ContentVersion, Position: 36, Quote: "text", Note: "note", Locator: p.Locator}
	call("a", notePath, note, 200)
	call("a", notePath, note, 200)
	call("b", notePath, nil, 404)
	var marks []annotation
	if err := json.Unmarshal(call("a", notePath, nil, 200).Body.Bytes(), &marks); err != nil || len(marks) != 1 || marks[0].Note != "note" || marks[0].Locator.Ratio != 0.4 || marks[0].Locator.Text == nil || *marks[0].Locator.Text != *in.Locator.Text {
		t.Fatal(err, marks)
	}
	badProgress := in
	badLocator := *in.Locator
	badLocator.Text = &textPosition{Offset: -1}
	badProgress.Locator = &badLocator
	call("a", path, badProgress, 400)
	invalid := note
	invalid.Locator = &badLocator
	call("a", notePath, invalid, 400)
	note.Revision = marks[0].Revision
	note.MutationID = "edit-bookmark-1"
	note.Note = "changed"
	call("a", notePath, note, 200)
	call("a", notePath, note, 200)
	note.MutationID = "edit-bookmark-2"
	call("a", notePath, note, 409)
	note.MutationID = ""
	const notesPath = "/api/annotations?all=1&q=changed"
	var library struct {
		Items []struct {
			ID   int64
			Mark annotation
		}
	}
	for _, tc := range []struct {
		who, path string
		count     int
	}{{"a", notesPath, 1}, {"b", notesPath, 0}, {"a", notesPath + "&offset=1", 0}, {"a", "/api/annotations?all=1&q=absent", 0}} {
		if err := json.Unmarshal(call(tc.who, tc.path, nil, 200).Body.Bytes(), &library); err != nil || len(library.Items) != tc.count || tc.count > 0 && library.Items[0].Mark.Note != "changed" {
			t.Fatal(tc, err, library)
		}
	}
	const itemPath = "/api/offline/item?kind=book&id=1"
	patch := map[string]any{"ReaderKey": progressKey(admin), "ContentVersion": p.ContentVersion, "Favorite": true, "Add": []string{"随笔"}}
	call("a", itemPath, patch, 200)
	call("a", itemPath, patch, 200)
	call("b", itemPath, nil, 404)
	var item struct {
		Favorite bool
		Tags     []string
		Marks    []annotation
		Progress progressRecord
		Reader   string
	}
	if err := json.Unmarshal(call("a", itemPath, nil, 200).Body.Bytes(), &item); err != nil || !item.Favorite || len(item.Tags) != 1 || len(item.Marks) != 1 || item.Marks[0].Note != "changed" || item.Progress.Revision != p.Revision || item.Progress.Position != 36 || item.Reader != progressKey(admin) {
		t.Fatal(err, item)
	}
	patch["Favorite"] = false
	patch["Remove"] = patch["Add"]
	delete(patch, "Add")
	call("a", itemPath, patch, 200)
	if err := json.Unmarshal(call("a", itemPath, nil, 200).Body.Bytes(), &item); err != nil || item.Favorite || len(item.Tags) != 0 {
		t.Fatal(err, item)
	}
	patch["ReaderKey"] = "other"
	call("a", itemPath, patch, 400)
	call("a", "/api/list?delta=1", map[string]string{"Action": "create", "Name": "旅行"}, 200)
	for _, kind := range []string{"book", "track"} {
		listPath := "/api/offline/item?kind=" + kind + "&id=1"
		version := read(kind).ContentVersion
		member := map[string]any{"ReaderKey": progressKey(admin), "ContentVersion": version, "ListMembership": map[string]bool{"旅行": true}}
		call("a", listPath, member, 200)
		call("a", listPath, member, 200)
		var result struct {
			Lists map[string]bool
		}
		if err := json.Unmarshal(call("a", listPath, nil, 200).Body.Bytes(), &result); err != nil || !result.Lists["旅行"] {
			t.Fatalf("%s membership: %v %+v", kind, err, result)
		}
		member["ListMembership"] = map[string]bool{"旅行": false, "已删除": true}
		call("a", listPath, member, 409)
		if err := json.Unmarshal(call("a", listPath, nil, 200).Body.Bytes(), &result); err != nil || !result.Lists["旅行"] {
			t.Fatalf("%s membership after failed batch: %v %+v", kind, err, result)
		}
		member["ListMembership"] = map[string]bool{"旅行": false}
		call("a", listPath, member, 200)
		if err := json.Unmarshal(call("a", listPath, nil, 200).Body.Bytes(), &result); err != nil || result.Lists["旅行"] {
			t.Fatalf("%s membership after removal: %v %+v", kind, err, result)
		}
	}
	var history []progressRecord
	if err := json.Unmarshal(call("a", "/api/progress?history=1&kind=book&id=1", nil, 200).Body.Bytes(), &history); err != nil || len(history) != 1 || history[0].Position != 36 {
		t.Fatal(err, history)
	}
	note.ContentVersion = "wrong"
	call("a", notePath, note, 409)
	note.Delete = true
	call("a", notePath, note, 200)
	if got := call("a", notePath, nil, 200).Body.String(); got != "[]\n" {
		t.Fatal(got)
	}
	elapsed := map[string]any{"ID": 1, "ReaderKey": progressKey(admin), "Visit": "offline-visit-01", "ContentVersion": p.ContentVersion}
	for _, ms := range []int{5000, 5000, 3000, 8000} {
		elapsed["ElapsedMS"] = ms
		call("a", "/api/offline/time", elapsed, 200)
	}
	call("b", "/api/offline/time", elapsed, 400)
	if got := read("book"); got.DurationMS != p.DurationMS+8000 || got.Position != p.Position || got.Revision != p.Revision {
		t.Fatal(got)
	}
	in.Heartbeat = true
	in.ElapsedMS = 30000
	call("a", path, in, 200)
	before := read("book")
	call("a", path, in, 200)
	if after := read("book"); after.Revision != 2 || after.Position != 36 || after.DurationMS != before.DurationMS {
		t.Fatal(after)
	}
	call("a", "/api/reading", map[string]int{"id": 1, "position": 3}, 200)
	if latest := read("book"); latest.Revision != 3 || latest.Locator != nil {
		t.Fatal(latest)
	}
	// A replacement can have fewer pages than the copy read offline. Return the
	// version conflict before validating the old page against the new file.
	old := read("book")
	book := s.books[1]
	book.Pages = 5
	book.Added = book.Added.Add(time.Second)
	s.books[1] = book
	stale := progressWrite{ID: 1, Position: 36, BaseRevision: &old.Revision, ContentVersion: old.ContentVersion,
		ReaderKey: progressKey(admin), MutationID: "old-copy-01"}
	var versionConflict struct{ Current progressRecord }
	if err := json.Unmarshal(call("a", path, stale, 409).Body.Bytes(), &versionConflict); err != nil ||
		versionConflict.Current.ContentVersion == old.ContentVersion {
		t.Fatalf("missing version conflict: %v %+v", err, versionConflict)
	}
	stale.ContentVersion = versionConflict.Current.ContentVersion
	call("a", path, stale, 400)
	stale.Position = 2
	call("a", path, stale, 200)
	note = annotation{UID: "migration-note", ContentVersion: versionConflict.Current.ContentVersion,
		Position: 2, Note: "keep the note", Quote: "keep this quote", ReaderKey: progressKey(admin), MutationID: "migration-create"}
	call("a", notePath, note, 200)
	book.Added = book.Added.Add(time.Second)
	s.books[1] = book
	// A lost response can be replayed even if the book changed in the meantime.
	call("a", notePath, note, 200)
	note.Revision, note.MutationID = 1, "migration-update"
	var moved struct {
		Version string
		Current annotation
	}
	if err := json.Unmarshal(call("a", notePath, note, 409).Body.Bytes(), &moved); err != nil ||
		moved.Version == note.ContentVersion || moved.Current.UID != note.UID || moved.Current.Revision != 1 {
		t.Fatalf("missing annotation version conflict: %v %+v", err, moved)
	}
	note.ContentVersion, note.Position = moved.Version, 1
	s.sessions["c"] = admin
	call("c", notePath, note, 200)
	call("a", notePath, note, 200)
	note.MutationID, note.Delete = "stale-delete", true
	call("a", notePath, note, 409)
	note.Delete = false
	if err := json.Unmarshal(call("a", notePath, nil, 200).Body.Bytes(), &marks); err != nil || len(marks) != 1 ||
		marks[0].UID != note.UID || marks[0].Revision != 2 || marks[0].Position != 1 ||
		marks[0].ContentVersion != moved.Version || marks[0].Note != note.Note || marks[0].Quote != note.Quote {
		t.Fatalf("unexpected migrated marks: %v %+v", err, marks)
	}
	t.Setenv("WACKY_NATIVE_AUDIO", "1")
	var ticket map[string]string
	json.Unmarshal(call("a", "/api/audio/ticket", true, 200).Body.Bytes(), &ticket)
	key := ticket["token"]
	call(key, "/api/catalog", nil, 401)
	call(key, "/api/progress?kind=book&id=1", nil, 401)
	p = read("track")
	in = progressWrite{Position: 12.25, Duration: 51, ReaderKey: progressKey(admin), ContentVersion: p.ContentVersion, BaseRevision: &p.Revision, MutationID: "track-001"}
	call(key, "/api/audio/progress?id=1&sync=1", in, 200)
	if read("track").Position != 12.25 {
		t.Fatal("missing audio progress")
	}
	if w := call("a", "/api/audio/progress?id=1", in, 200); w.Body.String() != "true\n" {
		t.Fatal(w.Body)
	}
	in.MutationID = "track-002"
	call(key, "/api/audio/progress?id=1&sync=1", in, 409)
	call("a", "/api/logout", true, 200)
	call(key, "/api/audio/file?id=1", nil, 401)
	s.state.OIDC.Enabled = true
	challenge := fmt.Sprintf("%x", sha256.Sum256([]byte("verifier")))
	s.finishMobileLogin(httptest.NewRecorder(), challenge, "b")
	code := s.handoffs[challenge].code
	body := map[string]string{"verifier": "verifier", "code": code}
	if w := call("x", "/api/oidc/redeem", body, 200); len(w.Result().Cookies()) != 1 {
		t.Fatal("no session")
	}
	call("x", "/api/oidc/redeem", body, 400)
}
