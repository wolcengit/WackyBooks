package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAIResponsesConnectionAndJob(t *testing.T) {
	s := aiFixture(t)
	s.books = map[int64]Book{1: {ID: 1, Library: 1, Path: "a.txt", Metadata: Metadata{Publisher: "甲"}}}
	s.rebuildHome(0)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/responses" || r.Header.Get("Accept") != "text/event-stream" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("unexpected Responses request", r.Method, r.URL.Path)
		}
		var req struct {
			Model, Instructions string
			Stream              bool
			Store               *bool
			Input               []struct{ Role, Content string }
			Text                struct{ Format struct{ Type string } }
			Messages            json.RawMessage
			ResponseFormat      json.RawMessage `json:"response_format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "mock" || !req.Stream || req.Store == nil || *req.Store || req.Instructions != aiPrompt || req.Text.Format.Type != "json_object" || req.Messages != nil || req.ResponseFormat != nil {
			t.Error("invalid Responses body", err)
			return
		}
		var payload struct {
			Kind  string
			Items []aiInput
		}
		if len(req.Input) != 1 || req.Input[0].Role != "user" || json.Unmarshal([]byte(req.Input[0].Content), &payload) != nil || payload.Kind != "publishers" || len(payload.Items) != 1 {
			t.Error("invalid input")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": ping\r\n\r\nevent: response.created\r\ndata: {\"type\":\"response.created\"}\r\n\r\n")
		for _, delta := range []string{`{"items":[{"source":"`, payload.Items[0].Source, `","target":"乙","reason":"规范","confidence":0.9}]}`} {
			fmt.Fprintf(w, "event: response.output_text.delta\r\ndata: {\"type\":\"response.output_text.delta\",\r\ndata: \"delta\":%q}\r\n\r\n", delta)
			w.(http.Flusher).Flush()
		}
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"total_tokens\":23}}}\n\n")
		w.(http.Flusher).Flush()
		// The client must finish on response.completed without waiting for EOF.
		<-r.Context().Done()
	}))
	defer model.Close()
	cfg := aiConfig{Enabled: true, Provider: "responses", BaseURL: model.URL + "/v1/", Model: "mock", Timeout: 3, Batch: 2, Key: "test-key"}
	aiRequest(t, s, "admin", "POST", "ai/config", cfg, 200)
	cfg.Key = ""
	if got := aiRequest(t, s, "admin", "POST", "ai/test", cfg, 200); !strings.Contains(got, `"tokens":23`) {
		t.Fatal(got)
	}
	aiRequest(t, s, "admin", "POST", "ai/jobs", aiSelection{Kind: "publishers", Scope: "all"}, 200)
	waitAI(t, s)
	var status string
	var tokens, done int
	if err := s.db.QueryRow("SELECT status,tokens,done FROM ai_jobs WHERE id=1").Scan(&status, &tokens, &done); err != nil || status != "completed" || tokens != 23 || done != 1 {
		t.Fatal(status, tokens, done, err)
	}
}

func TestAIResponsesEvents(t *testing.T) {
	const delta = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"{}\"}\n\n"
	for _, tc := range []struct {
		name, stream, want, problem string
		tokens                      int
		split                       bool
	}{
		{"done fallback", "event: response.output_text.done\ndata: {\"text\":\"{}\"}\n\nevent: response.completed\ndata: {}", "{}", "", 0, false},
		{"no repetition", delta + "data: {\"type\":\"response.output_text.done\",\"text\":\"{}\"}\n\ndata: {\"type\":\"response.completed\"}", "{}", "", 0, false},
		{"final only", `data: {"type":"response.completed","response":{"output":[{"type":"reasoning"},{"type":"message","content":[{"type":"output_text","text":"{}"}]}],"usage":{"total_tokens":7}}}`, "{}", "", 7, false},
		{"interrupted", delta, "", "完成事件", 0, false},
		{"early done", delta + "data: [DONE]", "", "完成事件", 0, false},
		{"malformed", "data: {", "", "格式错误", 0, false},
		{"failed", delta + `data: {"type":"response.failed","response":{"usage":{"total_tokens":5}}}`, "", "生成失败", 5, false},
		{"error", `data: {"type":"error","message":"private"}`, "", "生成失败", 0, false},
		{"truncated", delta + `data: {"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"},"usage":{"total_tokens":31}}}`, "", "截断", 31, true},
		{"filtered", `data: {"type":"response.incomplete","response":{"incomplete_details":{"reason":"content_filter"}}}`, "", "过滤", 0, false},
		{"refusal", delta + `data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"refusal"}]}]}}`, "", "拒绝", 0, false},
		{"oversize", `data: {"type":"response.output_text.delta","delta":"` + strings.Repeat("a", aiResponseLimit) + `"}`, "", "1 MiB", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, tokens, err := readAIResponses(strings.NewReader(tc.stream + "\n\n"))
			if got != tc.want || tokens != tc.tokens || (err == nil) != (tc.problem == "") || err != nil && (!strings.Contains(err.Error(), tc.problem) || strings.Contains(err.Error(), "private")) || errors.Is(err, errAIResponse) != tc.split {
				t.Errorf("content length %d, tokens %d, err %v", len(got), tokens, err)
			}
		})
	}
}
