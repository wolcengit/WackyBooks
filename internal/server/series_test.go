package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestSeriesFormats(t *testing.T) {
	allowed := strings.Fields("epub pdf txt mobi azw azw3 fb2 cbz chm")
	for _, format := range slices.Concat(supportedFormats, audioFormats, []string{"", "other"}) {
		b := Book{Format: format}
		if b.supportsSeries() != slices.Contains(allowed, format) {
			t.Errorf("unexpected series support for %q", format)
		}
	}
	s := aiFixture(t)
	books := map[string]Book{}
	for _, format := range allowed {
		books[format] = Book{Library: 1, Path: "作品." + format, Format: format}
	}
	b := books["epub"]
	b.Series = "选集"
	books["epub"] = b
	scan := func() {
		t.Helper()
		if err := s.indexBooks(books); err != nil {
			t.Fatal(err)
		}
		if err := s.restoreBookIndex(); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	count, evidence := s.groupEvidence("series", "选集")
	for _, path := range []string{"作品.mp4", "作品.md", "笔记.md", "视频.webm", "封面.png", "程序.go"} {
		books[path] = Book{Library: 1, Path: path, Format: fileFormat(path), Metadata: Metadata{Series: "TXD"}}
	}
	books["other"] = Book{Library: 1, Path: "其他.TXT", Format: "txt"}
	scan()
	if n, current := s.groupEvidence("series", "选集"); n != 1 || n != count || current != evidence {
		t.Fatal("non-book editions affected AI evidence")
	}
	if got := s.groupSummaries("series"); len(got) != 2 || got[0].Count != 1 || got[1].Count != 1 {
		t.Fatal(got)
	}
	for name, want := range map[string]int{"选集": 9, "未知系列": 1} {
		items, page := s.browse(url.Values{"view": {"series"}, "name": {name}}, map[int64]bool{1: true})
		if page.Selected != name || len(items) != want {
			t.Fatal(name, page, items)
		}
		for _, item := range items {
			if !slices.Contains(allowed, item.Format) {
				t.Errorf("series page contains %s", item.Path)
			}
		}
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM metadata_changes WHERE kind='series'").Scan(&n); err != nil || n != 0 {
		t.Fatal("unexpected placeholder cleanup", n, err)
	}
	for _, b := range s.books {
		if !b.supportsSeries() && (b.Series != "" || len(b.renameMetadata("series", map[string]string{"未知系列": "新系列"})) != 0) {
			t.Errorf("unexpected series for %s", b.Path)
		}
	}
}

func TestRestoreLegacySeries(t *testing.T) {
	s := aiFixture(t)
	if _, err := s.db.Exec(`INSERT INTO books(public_key,library_id,active,format,metadata,search_text)
 VALUES('video',1,1,'mp4','{"Title":"影片","Path":"影片.mp4","Format":"mp4","Series":"旧系列","Publisher":"发行商"}','旧系列')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.restoreBookIndex(); err != nil {
			t.Fatal(err)
		}
		var series, terms string
		if err := s.db.QueryRow(`SELECT json_extract(metadata,'$.Series'),search_text FROM books WHERE public_key='video'`).Scan(&series, &terms); err != nil {
			t.Fatal(err)
		}
		if series != "" || strings.Contains(terms, "旧系列") || !strings.Contains(terms, "发行商") || len(s.groupSummaries("series")) != 0 {
			t.Fatal(series, terms, s.groupSummaries("series"))
		}
	}
}
