package server

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestMetadataCleanupBatches(t *testing.T) {
	s := aiFixture(t)
	books := map[string]Book{}
	for i := range 513 {
		key := strconv.Itoa(i)
		books[key] = Book{Library: 1, Path: key + ".txt", Metadata: Metadata{Publisher: "TXD"}}
	}
	if err := s.indexBooks(books); err != nil {
		t.Fatal(err)
	}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	if len(s.home[1].groups["publishers"]["未知出版社"]) != 513 {
		t.Fatal("missing editions after cleanup")
	}
	var batches int
	if err := s.db.QueryRow("SELECT count(*) FROM metadata_changes WHERE origin='cleanup'").Scan(&batches); err != nil || batches != 3 {
		t.Fatal(err, batches)
	}
}

func TestMetadataCleanup(t *testing.T) {
	s := aiFixture(t)
	raw := Book{Library: 1, Path: "sample.txt", Metadata: Metadata{Publisher: "TXD", Authors: []string{"ＴｘＤ", "李明", "N/A"}, Series: "???"}}
	data, terms, err := raw.indexFields()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO books(public_key,library_id,metadata,search_text,active) VALUES('old',1,?,?,1)`, data, terms); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		if err := s.restoreBookIndex(); err != nil {
			t.Fatal(err)
		}
		b := s.books[1]
		if b.Publisher != want || b.Series != "未知系列" || !slices.Equal(b.Authors, []string{"未知作者", "李明"}) {
			t.Fatal(b.Metadata)
		}
		var text string
		if err := s.db.QueryRow("SELECT search_text FROM books WHERE id=1").Scan(&text); err != nil || !strings.Contains(text, strings.ToLower(want)) {
			t.Fatal(text, err)
		}
	}
	check("未知出版社")
	scan := func() {
		if err := s.indexBooks(map[string]Book{"old": raw}); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	check("未知出版社")
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM metadata_changes WHERE origin='cleanup'").Scan(&n); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	if err := s.undoChange(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	scan()
	check("TXD")
	fresh := map[string]Book{"old": raw, "new": {Library: 1, Path: "new.txt", Metadata: Metadata{Publisher: "txd", Authors: []string{"Unknown Author"}, Series: "N/A"}}}
	if err := s.indexBooks(fresh); err != nil {
		t.Fatal(err)
	}
	if b := fresh["new"]; b.Publisher != "未知出版社" || b.Series != "未知系列" || !slices.Equal(b.Authors, []string{"未知作者"}) {
		t.Fatal(b)
	}
	for kind := range unknownGroup {
		for _, valid := range []string{"DK", "MIT", "BBC", "TXD Press", "余华", "J.K.", "1984", "佚名", "Anonymous", "A"} {
			if placeholderName(kind, valid) {
				t.Errorf("unexpected cleanup %s %s", kind, valid)
			}
		}
	}
}
