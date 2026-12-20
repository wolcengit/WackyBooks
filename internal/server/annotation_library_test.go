package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAnnotationLibraryPaginationAndExport(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
INSERT INTO libraries (id,public_key,name,directory,sequence) VALUES (1,'public','public','/a',1),(2,'private','private','/b',2);
INSERT INTO books (id,public_key,library_id,title,active) VALUES (1,'yes',1,'Visible',1),(2,'no',2,'Private',1),(3,'gone',1,'Inactive',0);
INSERT INTO readers (id,public_key) VALUES (1,'member'),(2,'other');
INSERT INTO users (id,username,source,password_hash,disabled) VALUES (1,'member','local','',0),(2,'other','local','',0);
INSERT INTO grants (reader_id,library_id) VALUES (1,1),(2,1);`)
	if err != nil {
		t.Fatal(err)
	}
	insert := func(reader, book, updated int, note string) {
		t.Helper()
		uid := fmt.Sprintf("note-%04d", updated)
		body, _ := json.Marshal(annotation{UID: uid, Note: note, Quote: "First\nSecond", Position: 3, Revision: 1})
		if _, err := db.Exec("INSERT INTO annotations VALUES (?,?,?,?,?,?)", reader, book, uid, "v1", string(body), updated); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 32; i++ {
		insert(1, 1, i, fmt.Sprintf("match %02d", i))
	}
	insert(1, 1, 33, "unrelated")
	insert(1, 2, 34, "match private note")
	insert(1, 3, 35, "match inactive note")
	insert(2, 1, 36, "match other reader")
	expiry := time.Now().Add(time.Hour)
	s := &Server{db: db, sessions: map[string]Session{
		"member": {readerID: "member", Expires: expiry}, "other": {readerID: "other", Expires: expiry},
	}}
	get := func(who, path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if who != "" {
			r.AddCookie(&http.Cookie{Name: "wacky_session", Value: who})
		}
		w := httptest.NewRecorder()
		s.api(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w
	}
	const query = "/api/annotations?all=1&q=match"
	type notePage struct {
		Items []struct{ Mark annotation }
		More  bool
		Next  string
	}
	page := func(path string) (value notePage) {
		t.Helper()
		if err := json.Unmarshal(get("member", path, 200).Body.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	first := page(query)
	if len(first.Items) != 30 || !first.More || first.Next == "" || first.Items[0].Mark.Note != "match 32" {
		t.Fatal(first)
	}
	// A newer edit ahead of the cursor cannot move the next page backward.
	insert(1, 1, 37, "match newest")
	second := page(query + "&cursor=" + url.QueryEscape(first.Next))
	if second.More || second.Next != "" || len(second.Items) != 2 || second.Items[0].Mark.Note != "match 02" {
		t.Fatal(second)
	}
	get("member", query+"&cursor=invalid", 400)
	const exportURL = "/api/annotations/export?q=match&format="
	get("", exportURL+"md", 401)
	get("member", exportURL+"html", 400)
	md := get("member", exportURL+"md", 200)
	if !strings.HasPrefix(md.Header().Get("Content-Disposition"), "attachment") ||
		strings.Count(md.Body.String(), "## 位置 4") != 33 ||
		!strings.Contains(md.Body.String(), "> First\n> Second") ||
		strings.Contains(md.Body.String(), "other reader") || strings.Contains(md.Body.String(), "private note") ||
		strings.Contains(md.Body.String(), "inactive note") || strings.Contains(md.Body.String(), "unrelated") {
		t.Fatal(md.Header(), md.Body.String())
	}
	txt := get("other", exportURL+"txt", 200)
	if txt.Body.String() != "Visible\n位置 4\n\nFirst\nSecond\n\nmatch other reader\n\n" {
		t.Fatal(txt.Body.String())
	}
}
