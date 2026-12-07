package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTagLifecycleAfterStorageUpgrade(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`DROP TABLE book_tags; DROP TABLE tags; PRAGMA user_version=7;
		INSERT INTO libraries (id,public_key,name,directory,sequence) VALUES (1,'library','Books','/books',0);
		INSERT INTO books (id,public_key,library_id,active) VALUES (1,'book',1,1);`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	expires := time.Now().Add(time.Minute)
	s := &Server{
		db:    db,
		books: map[int64]Book{1: {ID: 1, Library: 1}},
		sessions: map[string]Session{
			"owner": {Admin: true, readerID: "owner", Expires: expires},
			"other": {readerID: "other", Expires: expires},
		},
	}
	post := func(session, body string, status int) []tag {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/tags", strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "wacky_session", Value: session})
		response := httptest.NewRecorder()
		s.api(response, req)
		if response.Code != status {
			t.Fatalf("%s: got %d, want %d: %s", body, response.Code, status, response.Body)
		}
		var tags []tag
		if status == http.StatusOK {
			if err := json.Unmarshal(response.Body.Bytes(), &tags); err != nil {
				t.Fatal(err)
			}
		}
		return tags
	}
	tags := post("owner", `{"action":"create","name":" 待读 ","book":1}`, 200)
	if len(tags) != 1 || tags[0].Name != "待读" || len(tags[0].Books) != 1 || tags[0].Books[0] != 1 {
		t.Fatalf("unexpected tags after create: %+v", tags)
	}
	id := tags[0].ID
	post("owner", `{"action":"create","name":"待读"}`, 409)
	post("other", fmt.Sprintf(`{"action":"delete","id":%d}`, id), 404)
	post("other", `{"action":"create","name":"待读","book":1}`, 404)
	otherTags := post("other", `{"action":"create","name":"待读"}`, 200)
	if len(otherTags) != 1 || otherTags[0].ID == id || len(otherTags[0].Books) != 0 {
		t.Fatalf("unexpected tags for second reader: %+v", otherTags)
	}
	tags = post("owner", fmt.Sprintf(`{"action":"rename","id":%d,"name":"已读"}`, id), 200)
	if tags[0].Name != "已读" || len(tags[0].Books) != 1 {
		t.Fatalf("unexpected tags after rename: %+v", tags)
	}
	tags = post("owner", fmt.Sprintf(`{"action":"assign","id":%d,"book":1,"assigned":false}`, id), 200)
	if len(tags[0].Books) != 0 {
		t.Fatalf("unexpected tags after unassign: %+v", tags)
	}
	if tags = post("owner", fmt.Sprintf(`{"action":"delete","id":%d}`, id), 200); len(tags) != 0 {
		t.Fatalf("unexpected tags after delete: %+v", tags)
	}
}
