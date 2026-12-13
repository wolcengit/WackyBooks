package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
)

func TestVideoCatalog(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(1,'one','one','/one',1),(2,'two','two','/two',2);
 INSERT INTO readers(id,public_key) VALUES(1,'reader'),(2,'other');
 INSERT INTO users(id,username,source,password_hash,disabled) VALUES(1,'reader','local','',0);
 INSERT INTO grants(reader_id,library_id) VALUES(1,1);`)
	if err != nil {
		t.Fatal(err)
	}
	state, err := loadSettings(db)
	if err != nil {
		t.Fatal(err)
	}
	s := Server{db: db, state: state}
	books := map[string]Book{}
	for i := 0; i < 28; i++ {
		format, lib := "mp4", int64(1)
		switch i {
		case 24:
			format = "webm"
		case 25:
			format = "txt"
		case 26, 27:
			lib = 2
		}
		name := fmt.Sprintf("sample%02d", i)
		books[name] = Book{Library: lib, Metadata: Metadata{Title: name}, Path: name + "." + format, Format: format}
	}
	if err := s.indexBooks(books); err != nil {
		t.Fatal(err)
	}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO reading(reader_id,book_id,position,opened_ms,progress) VALUES(1,?,12,1,35),(1,?,99,2,100),(1,?,1,3,1),(2,?,5,5,10)`, books["sample24"].ID, books["sample00"].ID, books["sample26"].ID, books["sample01"].ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query string
		count int
		more  bool
		first string
	}{
		{"", 24, true, "sample00"}, {"&page=2", 1, false, "sample24"}, {"&tab=recent", 1, false, "sample24"}, {"&library=2", 0, false, ""}, {"&format=webm&q=SAMPLE", 1, false, "sample24"}, {"&format=txt", 0, false, ""},
	} {
		w := httptest.NewRecorder()
		s.catalog(w, httptest.NewRequest("GET", "/api/catalog?view=video"+tc.query, nil), Session{readerID: "reader"})
		var result struct {
			Books   []shelfBook
			More    bool
			Reading map[int64]Reading
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 || len(result.Books) != tc.count || result.More != tc.more || tc.count > 0 && result.Books[0].Title != tc.first {
			t.Fatalf("%s: %v %s", tc.query, err, w.Body)
		}
		if tc.query == "&tab=recent" && (len(result.Reading) != 1 || result.Reading[books["sample24"].ID].Position != 12) {
			t.Fatal(result.Reading)
		}
	}
}
