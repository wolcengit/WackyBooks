package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMCPCatalog(t *testing.T) {
	s, _ := newCatalogTestServer(t)
	s.deviceCipher = testDeviceCipher(t)
	mux := http.NewServeMux()
	s.registerMCP(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 204 {
		t.Fatal("MCP intercepted the homepage")
	}

	w = httptest.NewRecorder()
	s.opdsKeys(w, httptest.NewRequest("POST", "/api/opds/keys", strings.NewReader(`{"Name":"MCP"}`)), Session{readerID: "owner"})
	var key opdsKey
	if err := json.Unmarshal(w.Body.Bytes(), &key); err != nil || key.Secret == "" {
		t.Fatal("missing device key")
	}

	post := func(path, header, value, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set(header, value)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != status || w.Header().Get("Set-Cookie") != "" || strings.Contains(w.Body.String(), key.Secret) {
			t.Fatalf("%s: unexpected MCP response status %d", path, w.Code)
		}
		return w.Body.String()
	}

	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	bearer := "Bearer " + key.Secret
	post("/", "Authorization", bearer, init, 204)
	post("/mcp", "Authorization", "", init, 401)
	post("/mcp", "apikey", key.Secret, init, 401)
	post("/mcp", "X-API-Key", key.Secret, init, 401)
	post("/mcp", "Authorization", "Basic "+key.Secret, init, 401)
	post("/mcp", "Authorization", "Bearer invalid", init, 401)
	post("/mcp", "Origin", "https://other.example", init, 403)
	info := post("/mcp", "Authorization", bearer, init, 200)
	if !strings.Contains(info, "WackyBooks") || !strings.Contains(info, `"version":"`+appVersion+`"`) {
		t.Fatal("missing server name or application version")
	}
	post("/mcp", "Authorization", bearer, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, 202)
	list := post("/mcp", "Authorization", bearer, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, 200)
	for _, name := range []string{"list_books", "search_books", "list_favorites"} {
		if !strings.Contains(list, `"name":"`+name+`"`) {
			t.Fatal(list)
		}
	}

	call := func(name, args string, wantError bool) mcpCatalog {
		t.Helper()
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, args)
		reply := post("/mcp", "Authorization", bearer, body, 200)
		var response struct {
			Result struct {
				StructuredContent mcpCatalog
				IsError           bool
			}
		}
		if err := json.Unmarshal([]byte(reply), &response); err != nil || response.Result.IsError != wantError ||
			(!wantError && response.Result.StructuredContent.Books == nil) || strings.Contains(reply, "Private") {
			t.Fatalf("%s: %s", name, reply)
		}
		return response.Result.StructuredContent
	}
	first := call("list_books", "{}", false)
	if len(first.Books) != 1 || first.Books[0].Title != "A & <一>" || !strings.HasPrefix(first.Books[0].ID, "urn:wackybooks:book:") ||
		strings.Join(first.Books[0].Authors, ",") != "张三" || first.NextPage == nil || *first.NextPage != 2 {
		t.Fatal(first)
	}
	last := call("search_books", `{"query":" 张三 ","page":2}`, false)
	if len(last.Books) != 1 || last.Books[0].Title != "b" || last.NextPage != nil {
		t.Fatal(last)
	}
	if noMatches := call("search_books", `{"query":"missing"}`, false); len(noMatches.Books) != 0 {
		t.Fatal(noMatches)
	}
	favorites := call("list_favorites", "{}", false)
	if len(favorites.Books) != 1 || favorites.Books[0].Title != "b" || favorites.NextPage != nil {
		t.Fatal(favorites)
	}
	call("search_books", `{"query":"  "}`, true)
	call("list_books", `{"page":0}`, true)
	call("list_favorites", `{"page":100000001}`, true)
	if _, err := s.db.Exec("DELETE FROM grants"); err != nil {
		t.Fatal(err)
	}
	if got := call("list_books", "{}", false); len(got.Books) != 0 {
		t.Fatal(got)
	}
	if _, err := s.db.Exec("DELETE FROM opds_keys WHERE id=?", key.ID); err != nil {
		t.Fatal(err)
	}
	post("/mcp", "Authorization", bearer, init, 401)
}
