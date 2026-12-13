package server

import (
	"fmt"
	"slices"
	"testing"
)

func TestRestoreBookGroupOrder(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(1,'one','书库','/books',1);
		INSERT INTO books(public_key,library_id,active,metadata) VALUES('offline',1,0,'invalid'),('detached',NULL,1,'invalid')`); err != nil {
		t.Fatal(err)
	}
	books := []Book{
		{Path: "目录/作品.pdf", DisplayName: "中篇", Metadata: Metadata{Authors: []string{"甲", "乙"}, Series: "合集"}},
		{Path: "目录/作品.epub", DisplayName: "安静", Metadata: Metadata{Authors: []string{"甲"}}},
		{Path: "目录/另一本.pdf", DisplayName: "安静", Metadata: Metadata{Authors: []string{"甲", "乙"}, Series: "合集"}},
		{Path: "目录/三.pdf", DisplayName: "繁體與简体", Metadata: Metadata{Authors: []string{"甲"}, Series: "合集"}},
		{Path: "目录/四.pdf", DisplayName: "Cafe\u0301", Metadata: Metadata{Authors: []string{"甲"}, Series: "合集"}},
		{Path: "目录/五.pdf", DisplayName: "Café", Metadata: Metadata{Authors: []string{"甲"}, Series: "合集"}},
	}
	for i, book := range books {
		book.Publisher = "出版社"
		book.Title = fmt.Sprintf("原名%d", i)
		meta, err := book.indexMetadata()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO books(id,public_key,library_id,active,metadata) VALUES(?,?,1,1,?)`, 10+i, i, meta); err != nil {
			t.Fatal(err)
		}
	}
	s := Server{db: db, state: State{Libraries: []Library{{ID: 1, Directory: "/books"}}}}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	if len(s.books) != len(books) || s.books[10].root != "/books" || !slices.Equal(s.directories[1], []string{"目录"}) {
		t.Fatal("incorrect restored books or directories")
	}
	lib := s.home[1]
	if !slices.Equal(lib.editions["目录/作品"], []int64{11, 10}) {
		t.Fatal("incorrect edition order")
	}
	want := []int64{11, 12, 13, 14, 15}
	slices.SortFunc(want, s.titleOrder())
	for kind, name := range map[string]string{"library": "目录", "authors": "甲", "series": "合集", "publishers": "出版社"} {
		if got := lib.groups[kind][name]; !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", kind, got, want)
		}
	}
	if got := lib.groups["authors"]["乙"]; !slices.Equal(got, []int64{12, 10}) {
		t.Errorf("wrong matching editions: %v", got)
	}
}

func BenchmarkRestoreBookIndex(b *testing.B) {
	const count = 71060
	db, err := openStorage(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	defer tx.Rollback()
	for i := 1; i <= 6; i++ {
		if _, err := tx.Exec(`INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(?,?,?,?,?)`, i, i, i, fmt.Sprintf("/books/%d", i), i); err != nil {
			b.Fatal(err)
		}
	}
	stmt, err := tx.Prepare(`INSERT INTO books(public_key,library_id,metadata,search_text,title,format,active) VALUES(?,?,?,?,?,'epub',1)`)
	if err != nil {
		b.Fatal(err)
	}
	defer stmt.Close()
	for i := range count {
		title := fmt.Sprintf("中国文学作品选集 第%05d卷", i*137%count)
		book := Book{DisplayName: title, Path: fmt.Sprintf("分类%d/%s.epub", i%17, title), Format: "epub",
			Metadata: Metadata{Title: title, Authors: []string{fmt.Sprintf("作者%d", i%5003)}, Publisher: fmt.Sprintf("出版社%d", i%97)}}
		if i%3 == 0 {
			book.Series = fmt.Sprintf("系列%d", i%523)
		}
		data, terms, err := book.indexFields()
		if err != nil {
			b.Fatal(err)
		}
		if _, err := stmt.Exec(i, i%6+1, data, terms, title); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	state, err := loadSettings(db)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		s := &Server{db: db, state: state}
		if err := s.restoreBookIndex(); err != nil {
			b.Fatal(err)
		}
		if len(s.books) != count || len(s.home) != 6 {
			b.Fatal("incomplete index")
		}
	}
}
