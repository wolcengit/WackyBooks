package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func aiFixture(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	db, err := openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`DROP TABLE ai_config; PRAGMA user_version=10; INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(1,'one','one','/one',1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	state, err := loadSettings(db)
	if err != nil {
		t.Fatal(err)
	}
	return &Server{state: state, db: db, sessions: map[string]Session{"admin": {Admin: true, Username: "Admin", Expires: time.Now().Add(time.Hour)}, "reader": {Expires: time.Now().Add(time.Hour)}}}
}
func aiRequest(t *testing.T, s *Server, session, method, path string, body any, status int) string {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, "/api/"+path, strings.NewReader(string(data)))
	r.AddCookie(&http.Cookie{Name: "wacky_session", Value: session})
	s.api(w, r)
	if w.Code != status {
		t.Fatalf("%s: want %d, got %d: %s", path, status, w.Code, w.Body.String())
	}
	return w.Body.String()
}
func waitAI(t *testing.T, s *Server) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) {
		s.aiWorker.Lock()
		running := s.aiWorker.running
		s.aiWorker.Unlock()
		if !running {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("worker did not stop")
}
func TestAIGovernance(t *testing.T) {
	s := aiFixture(t)
	scan := func(extra bool) {
		books := map[string]Book{}
		for _, name := range []string{"private.txt", "private.md"} {
			books[name] = Book{Library: 1, Path: name, Metadata: Metadata{Title: "private-title", Authors: []string{"甲 著", "乙 著", "甲"}, Publisher: "原社"}}
		}
		if extra {
			books["more"] = Book{Library: 1, Path: "more.txt", Metadata: Metadata{Authors: []string{"甲 著"}}}
		}
		if err := s.indexBooks(books); err != nil {
			t.Fatal(err)
		}
		if err := s.restoreBookIndex(); err != nil {
			t.Fatal(err)
		}
	}
	scan(false)
	for _, path := range []string{"config", "jobs", "history", "aliases", "review", "test"} {
		aiRequest(t, s, "reader", "POST", "ai/"+path, nil, 403)
	}
	call := func(path string, body any, status int) string {
		t.Helper()
		return aiRequest(t, s, "admin", "POST", path, body, status)
	}
	get := func(path string) string { t.Helper(); return aiRequest(t, s, "admin", "GET", "ai/"+path, nil, 200) }
	job := aiSelection{Kind: "authors", Scope: "incremental"}
	call("ai/jobs", job, 400)
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/api/chat" || strings.Contains(string(raw), "private") || r.Header.Get("Authorization") != "Bearer test-only" {
			t.Error("unexpected model input")
		}
		var request struct{ Messages []struct{ Content string } }
		if json.Unmarshal(raw, &request) != nil || len(request.Messages) != 2 {
			t.Error("bad payload")
			return
		}
		var input struct{ Items []aiInput }
		if json.Unmarshal([]byte(request.Messages[1].Content), &input) != nil {
			t.Error("bad input")
			return
		}
		var items []aiOutput
		score := 0.92
		for _, item := range input.Items {
			items = append(items, aiOutput{item.Source, strings.TrimSuffix(item.Source, " 著"), "去除署名后缀", &score})
		}
		result, _ := json.Marshal(map[string]any{"items": items})
		reply(w, map[string]any{"message": map[string]string{"content": string(result)}, "eval_count": 12})
	}))
	defer mock.Close()
	cfg := aiConfig{Provider: "ollama", BaseURL: mock.URL, Model: "test", Timeout: 5, Batch: 10, Enabled: true, Key: "test-only"}
	if strings.Contains(call("ai/config", cfg, 200)+get("config"), "test-only") {
		t.Fatal("key leaked")
	}
	cfg.Key = ""
	call("ai/test", cfg, 200)
	call("ai/jobs", job, 200)
	waitAI(t, s)
	if !strings.Contains(get("jobs"), `"tokens":12`) || !strings.Contains(get("jobs"), "completed") {
		t.Fatal(get("jobs"))
	}
	call("ai/jobs", job, 200)
	waitAI(t, s)
	if calls.Load() != 2 {
		t.Fatal("incremental cache miss", calls.Load())
	}
	var page struct {
		Items []struct {
			ID     int64
			Source string
			Count  int
		}
	}
	if err := json.Unmarshal([]byte(get("review")), &page); err != nil || len(page.Items) != 2 || page.Items[0].Count != 1 {
		t.Fatal(page, err)
	}
	if len(s.groupSummaries("authors")) != 3 {
		t.Fatal("analysis mutated books")
	}
	decision := map[string]any{"Action": "accept", "IDs": []int64{page.Items[0].ID, page.Items[1].ID}, "Remember": true}
	// One format lost its author, but the work and the set of edition IDs are unchanged.
	for id, b := range s.books {
		b.Authors = []string{"甲"}
		s.books[id] = b
		break
	}
	s.rebuildHome(0)
	call("ai/review", decision, 409)
	if !strings.Contains(get("review"), `"changed":true`) {
		t.Fatal("same-count edition change was not flagged")
	}
	scan(true)
	call("ai/review", decision, 409)
	var fresh struct {
		Items []struct {
			ID                   int64
			Count, PreviousCount int
			Evidence             string
			Changed              bool
		}
	}
	if err := json.Unmarshal([]byte(get("review")), &fresh); err != nil || len(fresh.Items) != 2 {
		t.Fatal(err, fresh)
	}
	evidence := map[int64]string{}
	var changed bool
	for _, row := range fresh.Items {
		evidence[row.ID] = row.Evidence
		changed = changed || row.Changed && row.Count == 2 && row.PreviousCount == 1
	}
	if !changed {
		t.Fatal("missing current and previous counts", fresh)
	}
	decision["Evidence"] = evidence
	call("ai/review", decision, 409)
	decision["Confirmed"] = true
	scan(false)
	call("ai/review", decision, 409)
	scan(true)
	call("ai/review", decision, 200)
	call("ai/review", decision, 409)
	if !strings.Contains(get("aliases"), `"total":2`) || !strings.Contains(get("history"), `"origin":"ai"`) {
		t.Fatal(get("aliases"), get("history"))
	}
	call("ai/history", map[string]int{"ID": 1}, 200)
	scan(false)
	call("ai/jobs", job, 200)
	waitAI(t, s)
	if err := json.Unmarshal([]byte(get("review")), &page); err != nil || len(page.Items) != 2 {
		t.Fatal(page, err)
	}
	decision = map[string]any{"Action": "accept", "IDs": []int64{page.Items[0].ID, page.Items[1].ID}, "Remember": true}
	call("ai/review", decision, 200)
	scan(false)
	for _, b := range s.books {
		if !slices.Equal(b.Authors, []string{"甲", "乙"}) {
			t.Fatal(b.Authors)
		}
	}
	scan(true)
	call("ai/jobs", aiSelection{Kind: "authors", Scope: "selected", Names: []string{"甲 著"}}, 200)
	waitAI(t, s)
	if calls.Load() != 3 || !strings.Contains(get("review"), "别名规则") {
		t.Fatal(get("review"), calls.Load())
	}
	if err := json.Unmarshal([]byte(get("review")), &page); err != nil || len(page.Items) != 1 {
		t.Fatal(page, err)
	}
	conflict := map[string]any{"Action": "accept", "IDs": []int64{page.Items[0].ID}, "Remember": true, "Target": "不同目标"}
	if !strings.Contains(call("ai/review", conflict, 409), "已有别名") || !strings.Contains(get("review"), `"total":1`) {
		t.Fatal("alias conflict should preserve the pending suggestion")
	}
	call("library/groups", map[string]string{"Kind": "authors", "Old": "乙", "Name": "丙"}, 200)
	if !strings.Contains(call("ai/history", map[string]int{"ID": 2}, 409), "后续变更") {
		t.Fatal("expected later change explanation")
	}
	call("ai/history", map[string]int{"ID": 3}, 200)
	call("library/groups", map[string]string{"Kind": "publishers", "Old": "原社", "Name": "新社"}, 200)
	call("ai/history", map[string]int{"ID": 2}, 200)
	call("ai/history", map[string]int{"ID": 2}, 409)
	if !strings.Contains(get("aliases"), `"total":0`) {
		t.Fatal("alias not removed")
	}
	for range 2 {
		for _, b := range s.books {
			if b.Title != "" && (!slices.Equal(b.Authors, []string{"甲 著", "乙 著", "甲"}) || b.Publisher != "新社") {
				t.Fatal(b.Metadata)
			}
		}
		if len(s.groupSummaries("authors")) != 3 {
			t.Fatal(s.groupSummaries("authors"))
		}
		scan(true)
	}
	cfg.BaseURL = "https://another.example.org/v1"
	if strings.Contains(call("ai/config", cfg, 200), `"HasKey":true`) {
		t.Fatal("key followed changed endpoint")
	}
}

func TestAIAutoApproval(t *testing.T) {
	s := aiFixture(t)
	books := map[string]Book{}
	for _, n := range []string{"A", "B", "C", "D", "E", "F", "G"} {
		books[n] = Book{Library: 1, Path: n + ".txt", Metadata: Metadata{Publisher: n}}
	}
	if err := s.indexBooks(books); err != nil {
		t.Fatal(err)
	}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var items []aiOutput
		for _, row := range []struct {
			from, to string
			score    float64
		}{
			{"A", "X", .951}, {"B", "X", .95}, {"C", "X", .94}, {"D", "未知出版社", 1}, {"E", "F", 1}, {"F", "G", 1}, {"G", "X", .99},
		} {
			items = append(items, aiOutput{row.from, row.to, "校对", &row.score})
		}
		data, _ := json.Marshal(map[string]any{"items": items})
		reply(w, map[string]any{"message": map[string]string{"content": string(data)}})
	}))
	defer model.Close()
	threshold := 101
	cfg := aiConfig{Enabled: true, Provider: "ollama", BaseURL: model.URL, Model: "test", Timeout: 5, Batch: 10, AutoApproveAbove: &threshold}
	aiRequest(t, s, "admin", "POST", "ai/config", cfg, 400)
	threshold = 95
	aiRequest(t, s, "admin", "POST", "ai/config", cfg, 200)
	aiRequest(t, s, "admin", "POST", "ai/jobs", aiSelection{Kind: "publishers", Scope: "all"}, 200)
	waitAI(t, s)
	history := aiRequest(t, s, "admin", "GET", "ai/history", nil, 200)
	if !strings.Contains(history, `"origin":"ai_auto"`) || !strings.Contains(history, `"count":1`) {
		t.Fatal(history)
	}
	if review := aiRequest(t, s, "admin", "GET", "ai/review", nil, 200); !strings.Contains(review, `"total":6`) {
		t.Fatal(review)
	}
	for _, b := range s.books {
		expected := strings.TrimSuffix(b.Path, ".txt")
		if expected == "A" {
			expected = "X"
		}
		if b.Publisher != expected {
			t.Fatal(b.Path, b.Publisher)
		}
	}
	aiRequest(t, s, "admin", "POST", "ai/history", map[string]int{"ID": 1}, 200)
	aiRequest(t, s, "admin", "POST", "ai/jobs", aiSelection{Kind: "publishers", Scope: "incremental"}, 200)
	waitAI(t, s)
	if jobs := aiRequest(t, s, "admin", "GET", "ai/jobs", nil, 200); !strings.Contains(jobs, `"calls":0`) || strings.Contains(jobs, `"failed"`) {
		t.Fatal(jobs)
	}
	for _, b := range s.books {
		if b.Publisher+".txt" != b.Path {
			t.Fatal(b.Path, b.Publisher)
		}
	}
}

func TestAIReviewDependencies(t *testing.T) {
	s := aiFixture(t)
	books := map[string]Book{}
	for _, n := range []string{"A", "B", "C", "D", "E", "F"} {
		books[n] = Book{Library: 1, Path: n + ".txt", Metadata: Metadata{Publisher: n}}
	}
	if err := s.indexBooks(books); err != nil {
		t.Fatal(err)
	}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO ai_jobs(kind,scope,selection,status,created,model) VALUES('publishers','all','{}','completed',1,'mock')`); err != nil {
		t.Fatal(err)
	}
	for i, pair := range [][2]string{{"A", "B"}, {"B", "C"}, {"D", "E"}, {"E", "D"}, {"F", "D"}} {
		count, evidence := s.groupEvidence("publishers", pair[0])
		if _, err := s.db.Exec(`INSERT INTO ai_suggestions(id,kind,source,target,reason,confidence,count,evidence,fingerprint,status,job_id) VALUES(?,'publishers',?,?,'test',1,?,?,'','pending',1)`, i+1, pair[0], pair[1], count, evidence); err != nil {
			t.Fatal(err)
		}
	}
	review := func(keep []int, status int) {
		t.Helper()
		aiRequest(t, s, "admin", "POST", "ai/review", map[string]any{"Action": "accept", "IDs": []int{1, 2, 3, 4, 5}, "Keep": keep, "Remember": true}, status)
	}
	review(nil, 409)
	review([]int{1}, 400)
	review([]int{3, 4}, 400)
	review([]int{4}, 200)
	if len(s.groupSummaries("publishers")) != 2 {
		t.Fatal(s.groupSummaries("publishers"))
	}
	for _, b := range s.books {
		expected := "C"
		if b.Path >= "D.txt" {
			expected = "E"
		}
		if b.Publisher != expected {
			t.Fatal(b.Path, b.Publisher)
		}
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM metadata_aliases WHERE (source IN ('A','B') AND target='C') OR (source IN ('D','F') AND target='E')`).Scan(&count); err != nil || count != 4 {
		t.Fatal(count, err)
	}
	if result := aiRequest(t, s, "admin", "GET", "ai/review?status=ignored", nil, 200); !strings.Contains(result, `"source":"E"`) {
		t.Fatal(result)
	}
	aiRequest(t, s, "admin", "POST", "ai/history", map[string]int{"ID": 1}, 200)
	for _, b := range s.books {
		if b.Publisher+".txt" != b.Path {
			t.Fatal(b.Path, b.Publisher)
		}
	}
}

func TestAIContentVariants(t *testing.T) {
	const row = `{"source":"甲","target":"乙","reason":"校正","confidence":"95%"}`
	for _, content := range []string{row, "[" + row + "]", "\ufeff```json\n{\"items\":[" + row + "]}\n```", strings.Replace(row, "95%", "0.95", 1)} {
		items, err := parseAIContent(content, "authors", []aiInput{{Source: "甲"}})
		if err != nil || *items["甲"].Confidence != .95 {
			t.Fatal(content, err)
		}
	}
	for content, want := range map[string]string{"": "未返回正文", "{": "完整", "[]": "实际返回", strings.Replace(row, "95%", "101%", 1): "置信度", strings.Replace(row, "甲", "丙", 1): "未原样", strings.Replace(row, "校正", "", 1): "理由"} {
		_, err := parseAIContent(content, "authors", []aiInput{{Source: "甲"}})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(content, err)
		}
	}
}

func TestAISplitRecovery(t *testing.T) {
	s := aiFixture(t)
	books := map[string]Book{}
	for _, n := range []string{"A", "B"} {
		books[n] = Book{Library: 1, Path: n + ".txt", Metadata: Metadata{Publisher: n}}
	}
	if err := s.indexBooks(books); err != nil {
		t.Fatal(err)
	}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	var invalid atomic.Bool
	invalid.Store(true)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []struct{ Content string } }
		var data struct{ Items []aiInput }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 || json.Unmarshal([]byte(req.Messages[1].Content), &data) != nil || len(data.Items) == 0 {
			t.Error("invalid input")
			return
		}
		name := data.Items[0].Source
		content := fmt.Sprintf(`{"source":%q,"target":"X","reason":"规范","confidence":"98%%"}`, name)
		finish := "stop"
		if len(data.Items) > 1 {
			finish = "length"
		} else if name == "B" && invalid.Load() {
			content = ""
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":%q,"message":{"content":%q}}],"usage":{"total_tokens":5}}`, finish, content)
	}))
	defer model.Close()
	threshold := 95
	cfg := aiConfig{Enabled: true, Provider: "compatible", BaseURL: model.URL, Model: "mock", Batch: 2, Timeout: 3, Retries: 1, AutoApproveAbove: &threshold}
	aiRequest(t, s, "admin", "POST", "ai/config", cfg, 200)
	aiRequest(t, s, "admin", "POST", "ai/jobs", aiSelection{Kind: "publishers", Scope: "all"}, 200)
	waitAI(t, s)
	check := func(status string, calls, done int) {
		t.Helper()
		var state, message string
		var count, tokens, progress int
		if err := s.db.QueryRow(`SELECT status,error,calls,tokens,done FROM ai_jobs WHERE id=1`).Scan(&state, &message, &count, &tokens, &progress); err != nil || state != status || count != calls || tokens != 5*calls || progress != done || status == "failed" && !strings.Contains(message, "未返回正文") {
			t.Fatal(state, message, count, tokens, progress, err)
		}
	}
	check("failed", 3, 0)
	if len(s.groupSummaries("publishers")) != 2 {
		t.Fatal("partial batch applied")
	}
	invalid.Store(false)
	aiRequest(t, s, "admin", "POST", "ai/jobs", map[string]any{"ID": 1, "Action": "resume"}, 200)
	waitAI(t, s)
	check("completed", 6, 2)
	if len(s.home[1].groups["publishers"]["X"]) != 2 {
		t.Fatal("split batch not applied")
	}
}

func TestAICompatibleValidation(t *testing.T) {
	for _, tc := range []struct {
		data string
		ok   bool
	}{
		{`{"items":[{"source":"甲","target":"乙","reason":"纠错","confidence":0.8}]}`, true},
		{`{"items":[{"source":"乙","target":"甲","reason":"错","confidence":1}]}`, false},
		{`{"items":[{"source":"甲","target":"乙","reason":"错","confidence":1.1}]}`, false},
		{`{"items":[]}`, false},
	} {
		model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/chat/completions" {
				t.Error(r.URL.Path)
			}
			fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}],"usage":{"total_tokens":23}}`, tc.data)
		}))
		cfg := aiConfig{Provider: "compatible", BaseURL: model.URL + "/v1", Timeout: 3}
		_, tokens, err := cfg.analyze(context.Background(), "authors", []aiInput{{Source: "甲"}})
		model.Close()
		if (err == nil) != tc.ok || tokens != 23 {
			t.Fatal(err, tokens)
		}
	}
}

func TestAIRecoveryAndIncrementalScan(t *testing.T) {
	s := aiFixture(t)
	s.books = map[int64]Book{}
	for id := int64(1); id <= 260; id++ {
		name := fmt.Sprintf("社%03d", id)
		s.books[id] = Book{ID: id, Library: 1, Path: name + ".txt", Metadata: Metadata{Publisher: name}}
	}
	s.rebuildHome(0)
	var calls atomic.Int32
	m := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []struct{ Content string } }
		var data struct{ Items []aiInput }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 || json.Unmarshal([]byte(req.Messages[1].Content), &data) != nil || len(data.Items) == 0 || len(data.Items) > 20 {
			t.Error("unexpected batch")
			return
		}
		n := calls.Add(1)
		if n == 2 || n == 3 {
			if data.Items[0].Source != "社021" {
				t.Error("incorrect retry cursor", data.Items[0].Source)
			}
			if n == 2 {
				w.WriteHeader(503)
				return
			}
		}
		var items []aiOutput
		score := 0.8
		for _, item := range data.Items {
			items = append(items, aiOutput{item.Source, item.Source + "社", "校正", &score})
		}
		out, _ := json.Marshal(map[string]any{"items": items})
		reply(w, map[string]any{"message": map[string]any{"content": string(out)}})
	}))
	defer m.Close()
	cfg := aiConfig{Provider: "ollama", BaseURL: m.URL, Model: "test", Timeout: 5, Batch: 20, Enabled: true, AfterScan: true}
	aiRequest(t, s, "admin", "POST", "ai/config", cfg, 200)
	s.afterScanAI()
	waitAI(t, s)
	check := func(status string, done int) {
		t.Helper()
		var actual string
		var count int
		if err := s.db.QueryRow(`SELECT status,done FROM ai_jobs WHERE id=1`).Scan(&actual, &count); err != nil || actual != status || count != done {
			t.Fatal(actual, count, err)
		}
	}
	check("failed", 20)
	aiRequest(t, s, "admin", "POST", "ai/jobs", map[string]any{"ID": 1, "Action": "resume"}, 200)
	waitAI(t, s)
	check("completed", 260)
	aiRequest(t, s, "admin", "POST", "ai/review", map[string]any{"Action": "ignore", "IDs": []int{1}}, 200)
	before := calls.Load()
	if _, err := s.db.Exec(`UPDATE ai_jobs SET status='running',cursor='',done=0 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := s.startAI(); err != nil {
		t.Fatal(err)
	}
	waitAI(t, s)
	check("completed", 260)
	if calls.Load() != before || !strings.Contains(aiRequest(t, s, "admin", "GET", "ai/review?status=ignored", nil, 200), `"total":1`) {
		t.Fatal("recovery should reuse cached decisions across cache windows")
	}
}

func TestAIJobPauseResumeAndCancel(t *testing.T) {
	s := aiFixture(t)
	s.books = map[int64]Book{1: {ID: 1, Library: 1, Path: "a.txt", Metadata: Metadata{Publisher: "甲"}}}
	s.rebuildHome(0)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	m := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { started <- struct{}{}; <-release }))
	defer m.Close()
	defer close(release)
	cfg := aiConfig{Provider: "ollama", BaseURL: m.URL, Model: "test", Timeout: 5, Batch: 1, Enabled: true}
	aiRequest(t, s, "admin", "POST", "ai/config", cfg, 200)
	id, err := s.queueAI(aiSelection{Kind: "publishers", Scope: "all"}, false)
	if err != nil {
		t.Fatal(err)
	}
	waitCall := func() {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("missing call")
		}
	}
	action := func(a string) {
		aiRequest(t, s, "admin", "POST", "ai/jobs", map[string]any{"ID": id, "Action": a}, 200)
	}
	waitCall()
	aiRequest(t, s, "admin", "GET", "library/groups?kind=publishers", nil, 200)
	action("pause")
	waitAI(t, s)
	action("resume")
	waitCall()
	action("cancel")
	waitAI(t, s)
	var status string
	if err := s.db.QueryRow(`SELECT status FROM ai_jobs WHERE id=?`, id).Scan(&status); err != nil || status != "canceled" {
		t.Fatal(status, err)
	}
}

func TestAIBatchHistory(t *testing.T) {
	s := aiFixture(t)
	books := map[string]Book{"one.txt": {Library: 1, Path: "one.txt", Format: "txt", Metadata: Metadata{Authors: []string{"甲"}, Publisher: "原社"}}}
	if err := s.indexBooks(books); err != nil {
		t.Fatal(err)
	}
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	rename := func(kind, old, name string) {
		t.Helper()
		aiRequest(t, s, "admin", "POST", "library/groups", map[string]string{"Kind": kind, "Old": old, "Name": name}, 200)
	}
	rename("authors", "甲", "乙")
	rename("authors", "乙", "丙")
	rename("publishers", "原社", "新社")
	if _, err := s.db.Exec(`INSERT INTO metadata_aliases(kind,source,target,change_id) VALUES
 ('authors','甲','乙',1),('authors','乙','丙',2),('publishers','原社','新社',3)`); err != nil {
		t.Fatal(err)
	}
	checkPage := func(path string, total int) {
		t.Helper()
		var page struct{ Total int }
		raw := aiRequest(t, s, "admin", "GET", "ai/"+path, nil, 200)
		if err := json.Unmarshal([]byte(raw), &page); err != nil || page.Total != total {
			t.Fatalf("%s: expected %d items, got %s", path, total, raw)
		}
	}
	checkBook := func(author, publisher string) {
		t.Helper()
		if len(s.books) != 1 || len(s.home[1].groups["authors"][author]) != 1 || len(s.home[1].groups["publishers"][publisher]) != 1 {
			t.Fatalf("unexpected index: %v", s.home[1].groups)
		}
		for _, b := range s.books {
			if !slices.Equal(b.Authors, []string{author}) || b.Publisher != publisher {
				t.Fatal(b.Metadata)
			}
		}
	}
	batch := func(method, path, action string, status int, ids ...int) {
		t.Helper()
		aiRequest(t, s, "admin", method, "ai/"+path, map[string]any{"IDs": ids, "Action": action}, status)
	}
	for _, path := range []string{"aliases", "history"} {
		aiRequest(t, s, "reader", "DELETE", "ai/"+path, map[string]int{"ID": 1}, 403)
		batch("DELETE", path, "", 400)
		batch("DELETE", path, "", 400, 1, 1)
		batch("DELETE", path, "", 400, -1)
		batch("DELETE", path, "", 409, 1, 999)
		checkPage(path, 3)
	}
	batch("DELETE", "aliases", "", 200, 1, 2)
	checkPage("aliases", 1)
	batch("DELETE", "history", "", 200, 2, 3)
	checkPage("history", 1)
	checkPage("history?deleted=1", 2)
	checkPage("history?deleted=1&kind=authors", 1)
	checkPage("aliases", 1)
	checkBook("丙", "新社")
	batch("POST", "history", "undo", 409, 2)
	batch("POST", "history", "undo", 409, 1)
	batch("POST", "history", "restore", 409, 1, 2)
	checkPage("history?deleted=1", 2)
	batch("POST", "history", "restore", 200, 2, 3)
	checkPage("history", 3)
	checkBook("丙", "新社")
	// Undoing #3 first must roll back when #2 still blocks #1.
	batch("POST", "history", "undo", 409, 1, 3)
	checkPage("aliases", 1)
	checkBook("丙", "新社")
	batch("POST", "history", "undo", 200, 1, 3, 2)
	checkBook("甲", "原社")
	checkPage("aliases", 0)
	batch("DELETE", "history", "", 200, 1, 3)
	batch("POST", "history", "restore", 200, 1, 3)
	batch("POST", "history", "undo", 409, 3)
	if err := s.restoreBookIndex(); err != nil {
		t.Fatal(err)
	}
	checkBook("甲", "原社")
}

func TestAIHistoryMigration(t *testing.T) {
	s := aiFixture(t)
	if _, err := s.db.Exec(`ALTER TABLE metadata_changes DROP COLUMN deleted;
 INSERT INTO metadata_changes(kind,names,actor,origin,count,created,undone) VALUES ('authors','{}','Admin','manual',1,100,200);
 PRAGMA user_version=16;`); err != nil {
		t.Fatal(err)
	}
	if err := initializeStorage(s.db); err != nil {
		t.Fatal(err)
	}
	raw := aiRequest(t, s, "admin", "GET", "ai/history", nil, 200)
	if !strings.Contains(raw, `"undone":200`) || !strings.Contains(raw, `"deleted":0`) {
		t.Fatal(raw)
	}
}

func TestAIBatchDeleteJobs(t *testing.T) {
	s := aiFixture(t)
	s.books = map[int64]Book{1: {ID: 1, Library: 1, Path: "a.txt", Metadata: Metadata{Publisher: "甲"}}}
	s.rebuildHome(0)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
	}))
	defer mock.Close()
	defer close(release)
	cfg := aiConfig{Provider: "ollama", BaseURL: mock.URL, Model: "test", Timeout: 10, Batch: 1, Enabled: true}
	aiRequest(t, s, "admin", "POST", "ai/config", cfg, 200)
	queue := func(kind string) int64 {
		t.Helper()
		id, err := s.queueAI(aiSelection{Kind: kind, Scope: "all"}, false)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	running := queue("publishers")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("model request did not start")
	}
	queued := queue("publishers")
	keep := queue("titles")
	if _, err := s.db.Exec(`INSERT INTO ai_suggestions(kind,source,target,reason,confidence,count,evidence,fingerprint,status,job_id)
 VALUES('publishers','旧名','新名','test',1,1,'','','pending',?)`, running); err != nil {
		t.Fatal(err)
	}
	remove := func(status int, ids ...int64) {
		t.Helper()
		aiRequest(t, s, "admin", "DELETE", "ai/jobs", map[string]any{"IDs": ids}, status)
	}
	aiRequest(t, s, "reader", "DELETE", "ai/jobs", map[string]int64{"ID": running}, 403)
	remove(400)
	remove(400, queued, queued)
	remove(409, running, 9999)
	if raw := aiRequest(t, s, "admin", "GET", "ai/jobs", nil, 200); !strings.Contains(raw, `"total":3`) || !strings.Contains(raw, `"status":"running"`) {
		t.Fatal(raw)
	}
	remove(200, queued, running)
	waitAI(t, s)
	var page struct {
		Items []struct {
			ID     int64
			Status string
		}
		Total  int
		Active bool
	}
	raw := aiRequest(t, s, "admin", "GET", "ai/jobs", nil, 200)
	if json.Unmarshal([]byte(raw), &page) != nil || page.Total != 1 || page.Active || len(page.Items) != 1 || page.Items[0].ID != keep || page.Items[0].Status != "completed" {
		t.Fatal(raw)
	}
	if raw := aiRequest(t, s, "admin", "GET", "ai/review", nil, 200); !strings.Contains(raw, "旧名") {
		t.Fatal(raw)
	}
	aiRequest(t, s, "admin", "POST", "ai/jobs", map[string]any{"Action": "resume", "ID": running}, 409)
	remove(409, keep, running)
	remove(200, keep)
	if raw := aiRequest(t, s, "admin", "GET", "ai/jobs", nil, 200); !strings.Contains(raw, `"total":0`) {
		t.Fatal(raw)
	}
}
