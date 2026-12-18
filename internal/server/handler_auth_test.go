package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAppVersion(t *testing.T) {
	s := &Server{state: State{Password: passwordHash("test-pass", token())}, sessions: make(map[string]Session)}
	anonymous := httptest.NewRecorder()
	s.api(anonymous, httptest.NewRequest("GET", "/api/session", nil))
	if anonymous.Code != 200 || strings.Contains(anonymous.Body.String(), `"version"`) {
		t.Fatalf("unexpected anonymous session: %s", anonymous.Body)
	}

	login := httptest.NewRecorder()
	s.api(login, httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"Password":"test-pass"}`)))
	if login.Code != 200 || len(login.Result().Cookies()) == 0 {
		t.Fatalf("login failed: %s", login.Body)
	}
	req := httptest.NewRequest("GET", "/api/session", nil)
	req.AddCookie(login.Result().Cookies()[0])
	session := httptest.NewRecorder()
	s.api(session, req)
	for field, response := range map[string]*httptest.ResponseRecorder{"Version": login, "version": session} {
		var data map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil || data[field] != appVersion {
			t.Fatalf("expected %s = %q, got %s", field, appVersion, response.Body)
		}
	}
}

func TestLoginSource(t *testing.T) {
	state := State{LDAP: LDAPConfig{Enabled: true}, Users: map[string]User{
		"one": {Username: "reader", Source: "local", Disabled: true},
		"two": {Username: "someone", Source: "ldap"},
	}}
	for name, want := range map[string]bool{"ADMIN": false, "reader": false, "READER": false, "reader@example.org": true, "someone": true, "new": true} {
		if _, _, got := state.loginSource(name); got != want {
			t.Errorf("%q: LDAP=%v, want %v", name, got, want)
		}
	}
	state.LDAP.Enabled = false
	if _, _, useLDAP := state.loginSource("someone"); useLDAP {
		t.Fatal("disabled LDAP selected")
	}
}
