package server

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCHMIndexAndContent(t *testing.T) {
	pages, images, toc := listCHM([]byte("Path = docs/Page 2.HTM\nSize = 30\n\nPath = home.html\nSize = 25\n\nPath = c.HHC\nSize = 98\n\nPath = img/p.png\nSize = 294\n\nPath = #SYSTEM\nSize = 300\n"))
	if len(pages) != 2 || len(images) != 1 || toc == nil {
		t.Fatal(pages, images, toc)
	}
	idx := buildCHMIndex(pages, images, toc, []byte(`<UL>
	<li><OBJECT type="text/sitemap"><param name="Name" value="第一章"><PARAM NAME="Local" VALUE="Home.html"></OBJECT>
	<li><object><param name="Local" value="docs\page%202.htm"><param name="Name" value="第二章"></object></UL>`))
	if !slices.Equal(idx.titles, []string{"第一章", "第二章"}) {
		t.Fatal(idx.titles)
	}
	fallback := buildCHMIndex(pages, images, nil, nil)
	if !slices.Equal(fallback.titles, []string{"Page 2.HTM", "home.html"}) {
		t.Fatal(fallback.titles)
	}
	body, err := idx.render("docs/Page 2.HTM", []byte(`<title>omit</title><h1 id="chapter">第二章</h1>
	<a href="../home.html#top">前言</a><a href="#chapter">本章</a>
	<img src="../img/p.png" onerror="omit"><img src="https://example.org/omit">
	<script>omit()</script><object>omit</object><style>omit</style>
	<a href="javascript:omit()" style="omit">链接</a><p>&lt;字&gt;</p>`), "/api/book/9/resource?index=")
	if err != nil || strings.Contains(body, "omit") {
		t.Fatal(body, err)
	}
	for _, want := range []string{`data-anchor="chapter"`, `data-chapter="0" data-fragment="top"`, `data-chapter="1"`, `src="/api/book/9/resource?index=0"`, "&lt;字&gt;"} {
		if !strings.Contains(body, want) {
			t.Error(want, body)
		}
	}
}

func TestCHMOutlineRetainsNestedFragments(t *testing.T) {
	pages := []chmEntry{{name: "docs/second.htm"}, {name: "first.htm"}, {name: "extra.htm"}}
	toc := &chmEntry{name: "docs/toc.hhc"}
	idx := buildCHMIndex(pages, nil, toc, []byte(`<ul>
	 <li><object><param name="Name" value="Part one"></object>
	   <ul><li><object><param name="Name" value="Start"><param name="Local" value="/first.htm"></object>
	     <ul><li><object><param name="Name" value="Section"><param name="Local" value="/first.htm#inside"></object></ul>
	   <li><object><param name="Name" value="Second"><param name="Local" value="second.htm"></object></ul>
	 <li><object><param name="Name" value="Missing"><param name="Local" value="missing.htm"></object>
	 </ul>`))
	if !slices.Equal(idx.titles, []string{"Start", "Second", "extra.htm"}) {
		t.Fatal(idx.titles)
	}
	if len(idx.outline) != 2 || idx.outline[0].Title != "Part one" || idx.outline[0].Index != nil ||
		len(idx.outline[0].Children) != 2 || idx.outline[1].Index != nil {
		t.Fatalf("wrong root entries: %+v", idx.outline)
	}
	first, second := idx.outline[0].Children[0], idx.outline[0].Children[1]
	if first.Index == nil || *first.Index != 0 || second.Index == nil || *second.Index != 1 ||
		len(first.Children) != 1 || first.Children[0].Index == nil || *first.Children[0].Index != 0 ||
		first.Children[0].Fragment != "inside" {
		t.Fatalf("wrong chapter targets: %+v %+v", first, second)
	}
}

func TestCHMEncoding(t *testing.T) {
	for _, tc := range []struct{ enc, html string }{
		{"Big5", "<meta charset=big5><p>繁體中文閱讀測試</p>"},
		{"GB18030", "<meta http-equiv=Content-Type content='text/html; charset=gb2312'>中文阅读测试"},
		{"Big5", "<p>這是繁體中文閱讀測試，第一章。</p>"},
		{"GB18030", "<p>这是简体中文阅读测试，第一章。</p>"},
		{"UTF-8", "<meta charset=gbk>简体和繁體"},
	} {
		data, err := txtEncodings[tc.enc].NewEncoder().Bytes([]byte(tc.html))
		if err != nil {
			t.Fatal(err)
		}
		if got := chmDecode(data); got != tc.html {
			t.Errorf("%s: %s", tc.enc, got)
		}
	}
}

func TestCHMLimitsAndMissingTool(t *testing.T) {
	if _, err := chmRun(context.Background(), nil, &chmEntry{"large.html", chmTextLimit + 1}, chmTextLimit); !errors.Is(err, errCHMLimit) {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "bad.chm"), []byte("invalid CHM"), 0600); err != nil {
		t.Fatal(err)
	}
	book := Book{ID: 1, Format: "chm", root: root, Path: "bad.chm"}
	check := func(action string, code int) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/book/1/"+action, nil)
		r.SetPathValue("action", action)
		w := httptest.NewRecorder()
		serveBook(w, r, book)
		if w.Code != code {
			t.Fatal(action, w.Code, w.Body.String())
		}
	}
	if _, err := exec.LookPath("7zz"); err == nil {
		check("manifest", 422)
	} else if _, err := exec.LookPath("7z"); err == nil {
		check("manifest", 422)
	}
	t.Setenv("PATH", root)
	check("manifest", 503)
	check("download", 200)
}

func TestCHMLibraryUpgrade(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`INSERT INTO libraries(public_key,name,directory,sequence,kind,formats) VALUES
	('one','One','/books',0,'books','epub,pdf,txt'),
	('two','Two','/mixed',1,'mixed','epub,pdf,txt')`); err != nil {
		t.Fatal(err)
	}
	state, err := loadSettings(db)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(state.Libraries[0].Formats, "chm") || slices.Contains(state.Libraries[1].Formats, "chm") {
		t.Fatal(state.Libraries)
	}
}
