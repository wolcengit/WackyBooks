package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLDAPUserEdit(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Server{db: db}
	s.state.putUser("directory", User{Source: "ldap", Username: "reader"})
	for _, tc := range []struct {
		body     string
		status   int
		disabled bool
	}{
		{`{"ID":"directory","Role":""}`, 400, false},
		{`{"ID":"directory","Source":"local","Username":"other","Disabled":true}`, 400, false},
		{`{"ID":"directory","Username":"","Disabled":true}`, 400, false},
		{`{"ID":"directory","Disabled":true}`, 200, true},
		{`{"ID":"directory","Username":"reader","Disabled":false}`, 200, false},
	} {
		w := httptest.NewRecorder()
		s.userManagement(w, httptest.NewRequest("POST", "/api/users", strings.NewReader(tc.body)))
		u := s.state.Users["directory"]
		if w.Code != tc.status || u.Username != "reader" || u.Source != "ldap" || u.Disabled != tc.disabled {
			t.Fatalf("edit %s: status %d, user %+v", tc.body, w.Code, u)
		}
	}
}
