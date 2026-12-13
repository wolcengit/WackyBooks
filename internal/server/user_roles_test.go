package server

import (
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestUserRoles(t *testing.T) {
	s := aiFixture(t)
	post := func(path string, data any, status int) {
		t.Helper()
		aiRequest(t, s, "admin", "POST", path, data, status)
	}
	post("users", map[string]string{"Username": "staff", "Password": "test-pass"}, 200)
	id, u := s.state.localUser("staff")
	if id == "" || u.Role != "user" {
		t.Fatal("expected ordinary user")
	}
	post("users/access", map[string]any{"ID": id, "LibraryIDs": []int64{1}}, 200)
	login := func(admin bool) string {
		t.Helper()
		w := httptest.NewRecorder()
		s.api(w, httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"Username":"staff","Password":"test-pass"}`)))
		if w.Code != 200 {
			t.Fatal(w.Body)
		}
		key := w.Result().Cookies()[0].Value
		session := s.sessions[key]
		if session.Admin != admin || !s.canAccessLibrary(session, 1) || s.canAccessLibrary(session, 2) != admin {
			t.Fatal("incorrect library access")
		}
		r := httptest.NewRequest("GET", "/opds", nil)
		r.SetBasicAuth("staff", "test-pass")
		opds, err := s.opdsLogin(r)
		if err != nil || opds.readerID != id || opds.Admin != admin {
			t.Fatal("incorrect OPDS role", err)
		}
		for _, path := range []string{"users", "library/groups?kind=authors", "ai/config", "tasks"} {
			status := 403
			if admin {
				status = 200
			}
			aiRequest(t, s, key, "GET", path, nil, status)
		}
		return key
	}
	key := login(false)
	for _, role := range []string{"admin", "user"} {
		post("users", map[string]string{"ID": id, "Role": role}, 200)
		aiRequest(t, s, key, "GET", "users", nil, 401)
		state, err := loadSettings(s.db)
		if err != nil || state.Users[id].Role != role || !slices.Equal(state.Users[id].LibraryIDs, []int64{1}) {
			t.Fatal("role or grants not persisted", err)
		}
		key = login(role == "admin")
		if role == "admin" {
			post("users/access", map[string]string{"ID": id}, 400)
			aiRequest(t, s, key, "POST", "password", map[string]string{"Current": "test-pass", "Password": "test-pass"}, 200)
			if s.state.Password != "" {
				t.Fatal("changed built-in password")
			}
		}
	}
	post("users", map[string]string{"ID": id, "Role": "invalid"}, 400)
}

func TestRoleMigration(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`ALTER TABLE users DROP COLUMN role;
INSERT INTO readers(id,public_key) VALUES(1,'local'),(2,'ldap'),(3,'oidc');
INSERT INTO users SELECT id,public_key,public_key,'',0 FROM readers WHERE id IN (1,2,3);
PRAGMA user_version=13;`); err != nil {
		t.Fatal(err)
	}
	if err := initializeStorage(db); err != nil {
		t.Fatal(err)
	}
	state, err := loadSettings(db)
	if err != nil || state.Users["local"].Role != "user" {
		t.Fatal("migration", err)
	}
	for _, source := range []string{"ldap", "oidc"} {
		u := state.Users[source]
		if u.Role != "user" || u.isAdmin() {
			t.Fatal(source)
		}
		u.Role = "admin"
		if !u.isAdmin() {
			t.Fatal(source)
		}
	}
}

func TestManualRolesUpgrade(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`ALTER TABLE users DROP COLUMN role;
ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT '' CHECK(role IN ('','user','admin'));
INSERT INTO readers(id,public_key) VALUES(1,'ldap'),(2,'oidc');
INSERT INTO users VALUES(1,'reader','ldap','',0,''),(2,'staff','oidc','',0,'admin');
INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(1,'one','one','/one',1);
INSERT INTO grants(reader_id,library_id) VALUES(1,1);
PRAGMA user_version=14;`); err != nil {
		t.Fatal(err)
	}
	if err := initializeStorage(db); err != nil {
		t.Fatal(err)
	}
	state, err := loadSettings(db)
	if err != nil || state.Users["ldap"].Role != "user" || !state.Users["oidc"].isAdmin() || !slices.Equal(state.Users["ldap"].LibraryIDs, []int64{1}) {
		t.Fatal("role migration lost manual permissions", err)
	}
}
