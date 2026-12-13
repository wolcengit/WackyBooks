package server

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDisplayNameLifecycle(t *testing.T) {
	s := aiFixture(t)
	root := t.TempDir()
	s.state.Libraries[0].Directory = root
	s.state.Libraries[0].Formats = []string{"txt", "md", "mp4"}
	const source = "山间来信（第2卷）【微信:abc123】"
	const target = "山间来信（第2卷）"
	for name, data := range map[string]string{
		source + ".txt": "正文", source + ".md": "正文", source + ".json": `{"Title":"原始书名"}`,
		target + ".txt": "不同作品", "微信开发.mp4": "video",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	scan := func() {
		t.Helper()
		if err := s.scanScope(1, &scanStats{logger: slog.Default()}, nil); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	if len(s.books) != 4 || s.home[1].groups["titles"] != nil {
		t.Fatal("unexpected scan or eager title index", s.books)
	}
	// Simulate a database from before display names existed.
	if _, err := s.db.Exec(`UPDATE books SET metadata=json_remove(metadata,'$.DisplayName'),title='原始书名' WHERE json_extract(metadata,'$.Title')='原始书名'`); err != nil {
		t.Fatal(err)
	}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		for id, b := range s.books {
			if !strings.HasPrefix(b.Path, source) {
				continue
			}
			var order string
			if err := s.db.QueryRow("SELECT title FROM books WHERE id=?", id).Scan(&order); err != nil || order != strings.ToLower(want) {
				t.Fatal(order, err)
			}
			if b.Title != "原始书名" || compactBook(b).DisplayName != want || opdsPublication(b).Title != want {
				t.Fatal(b)
			}
			if _, err := os.Stat(filepath.Join(root, b.Path)); err != nil {
				t.Fatal(err)
			}
		}
		for _, groups := range s.home[1].groups {
			for _, ids := range groups {
				if !slices.IsSortedFunc(ids, s.titleOrder()) {
					t.Fatal("unsorted", ids)
				}
			}
		}
	}
	check(source)
	call := func(path string, body any) {
		t.Helper()
		aiRequest(t, s, "admin", "POST", path, body, 200)
	}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
			t.Error(err)
			return
		}
		var input struct{ Items []aiInput }
		if !strings.Contains(request.Messages[0].Content, "微信") || json.Unmarshal([]byte(request.Messages[1].Content), &input) != nil ||
			len(input.Items) != 1 || input.Items[0].Source != source || input.Items[0].Count != 1 || len(input.Items[0].Candidates) != 0 {
			t.Error(request)
		}
		score := 0.97
		result, _ := json.Marshal(map[string]any{"items": []aiOutput{{source, target, "移除微信号", &score}}})
		reply(w, map[string]any{"message": map[string]string{"content": string(result)}})
	}))
	defer mock.Close()
	call("ai/config", aiConfig{Provider: "ollama", BaseURL: mock.URL, Model: "test", Timeout: 5, Batch: 8, Enabled: true})
	call("ai/jobs", aiSelection{Kind: "titles", Scope: "search", Query: "微信"})
	waitAI(t, s)
	var page struct {
		Items []struct {
			ID     int64
			Target string
		}
	}
	raw := aiRequest(t, s, "admin", "GET", "ai/review?kind=titles", nil, 200)
	if json.Unmarshal([]byte(raw), &page) != nil || len(page.Items) != 1 || page.Items[0].Target != target {
		t.Fatal(raw)
	}
	check(source)
	call("ai/review", map[string]any{"Action": "accept", "IDs": []int64{page.Items[0].ID}})
	check(target)
	if count, _ := s.groupEvidence("titles", target); count != 2 || len(s.home[1].editions) != 3 {
		t.Fatal("distinct works were merged", count)
	}
	scan()
	check(target)
	call("ai/history", map[string]int{"ID": 1})
	check(source)
	if count, _ := s.groupEvidence("titles", target); count != 1 {
		t.Fatal("undo affected unrelated title", count)
	}
	var matches struct{ Items []shelfBook }
	raw = aiRequest(t, s, "admin", "GET", "library/groups?kind=titles&source="+url.QueryEscape(source), nil, 200)
	if json.Unmarshal([]byte(raw), &matches) != nil || len(matches.Items) != 1 {
		t.Fatal(raw)
	}
	edit := map[string]any{"Kind": "titles", "Old": source, "Name": "A 新名称", "BookID": matches.Items[0].ID}
	aiRequest(t, s, "admin", "DELETE", "library/groups", edit, 400)
	call("library/groups", edit)
	check("A 新名称")
	for _, word := range []string{"原始书名", "abc123", "新名称"} {
		var result struct{ Books []Book }
		raw := aiRequest(t, s, "admin", "GET", "search?q="+url.QueryEscape(word), nil, 200)
		if json.Unmarshal([]byte(raw), &result) != nil || len(result.Books) != 2 || result.Books[0].DisplayName != "A 新名称" {
			t.Fatal(raw)
		}
	}
	scan()
	check("A 新名称")
}

func TestTitleAutoApproval(t *testing.T) {
	score, threshold := 0.99, 90
	for _, tc := range []struct {
		source, target string
		allowed        bool
	}{
		{"山间来信【微信:abc123】", "山间来信", true},
		{"山间来信 微信：XXX", "山间来信", true},
		{"微信营销实战", "营销实战", false},
		{"山间来信 第2卷 微信:abc123", "山间来信", false},
		{"AI 微信:abc123", "改写书名", false},
	} {
		job := aiJob{aiSelection: aiSelection{Kind: "titles"}}
		item := analysisItem{aiInput: aiInput{Source: tc.source}, output: aiOutput{Target: tc.target, Confidence: &score}}
		change := job.automaticChanges([]analysisItem{item}, &threshold)
		if (change.Names[tc.source] == tc.target) != tc.allowed {
			t.Error(tc, change)
		}
	}
}

func TestTitleBatchKeepsBrowseOrder(t *testing.T) {
	s := aiFixture(t)
	books := map[string]Book{}
	for i := range 240 {
		file := fmt.Sprintf("dir/%03d.txt", i)
		books[file] = Book{Library: 1, Path: file, Format: "txt", Metadata: Metadata{Authors: []string{"同一作者"}}}
	}
	if err := s.indexBooks(books); err != nil {
		t.Fatal(err)
	}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		for _, field := range []string{"authors", "library", "series", "publishers"} {
			for _, ids := range s.home[1].groups[field] {
				if len(ids) != len(books) || !slices.IsSortedFunc(ids, s.titleOrder()) || len(slices.Compact(slices.Clone(ids))) != len(books) {
					t.Fatalf("incorrect %s browse index after rename", field)
				}
			}
		}
	}
	for _, size := range []int{8, 130} {
		change := groupChange{Kind: "titles", Names: map[string]string{}, Actor: "test"}
		for i := range size {
			change.Names[fmt.Sprintf("%03d", i)] = "同名书"
		}
		updates, publish := s.prepareGroups(&change)
		if err := s.saveGroupRename(t.Context(), updates, change); err != nil {
			t.Fatal(err)
		}
		publish()
		check()
		if count, _ := s.groupEvidence("titles", "同名书"); count != size {
			t.Fatalf("got %d works, want %d", count, size)
		}
		var id int64
		if err := s.db.QueryRow("SELECT max(id) FROM metadata_changes").Scan(&id); err != nil {
			t.Fatal(err)
		}
		if err := s.undoChange(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		check()
		if count, _ := s.groupEvidence("titles", "同名书"); count != 0 {
			t.Fatal("undo left stale titles")
		}
	}
}
