package server

import (
	"bytes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOPDSDeviceKeys(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`DROP TABLE opds_keys; PRAGMA user_version=8;`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	expires := time.Now().Add(time.Hour)
	s := Server{db: db, state: State{Password: "configured", Libraries: []Library{{ID: 1, Name: "Books"}}, Users: map[string]User{"one": {Source: "local", LibraryIDs: []int64{1}}}}, sessions: map[string]Session{
		"reader": {Expires: expires, readerID: "one", Source: "local"}, "admin": {Expires: expires, Admin: true, Source: "local"},
	}}
	s.deviceCipher = testDeviceCipher(t)
	mux := http.NewServeMux()
	s.registerOPDS(mux)
	mux.HandleFunc("/api/", s.api)
	request := func(session, method, path, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if session != "" {
			r.AddCookie(&http.Cookie{Name: "wacky_session", Value: session})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s status: %d", method, w.Code)
		}
		return w.Body.String()
	}
	manage := func(session, method, body string, status int) string {
		t.Helper()
		return request(session, method, "/api/opds/keys", body, status)
	}
	copyKey := func(session, body string, status int) string {
		t.Helper()
		return request(session, "POST", "/api/opds/keys/copy", body, status)
	}
	feed := func(secret string, basic bool, status int, visible bool) {
		t.Helper()
		r := httptest.NewRequest("GET", "/opds/libraries", nil)
		if basic {
			r.SetBasicAuth("apikey", secret)
		} else {
			r.Header.Set("Authorization", "Bearer "+secret)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status || strings.Contains(w.Body.String(), "<title>Books</title>") != visible {
			t.Fatalf("unexpected feed status or permissions: %d", w.Code)
		}
	}
	manage("", "GET", "", 401)
	manage("reader", "POST", `{"Name":" "}`, 400)
	var key opdsKey
	if err := json.Unmarshal([]byte(manage("reader", "POST", `{"Name":"Phone"}`, 200)), &key); err != nil || key.Secret == "" || key.ID == 0 {
		t.Fatal("missing key")
	}
	manage("reader", "POST", `{"Name":"Phone"}`, 409)
	list := manage("reader", "GET", "", 200)
	if !strings.Contains(list, "Phone") || strings.Contains(list, "Secret") || strings.Contains(list, key.Secret) {
		t.Fatal("invalid key listing")
	}
	if strings.Contains(manage("admin", "GET", "", 200), "Phone") {
		t.Fatal("wrong owner")
	}
	digest := sha256.Sum256([]byte(key.Secret))
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM opds_keys WHERE digest=?`, digest[:]).Scan(&n); err != nil || n != 1 {
		t.Fatal("missing digest")
	}
	body := fmt.Sprintf(`{"ID":%d}`, key.ID)
	copyKey("", body, 401)
	copyKey("admin", body, 404)
	var sealed []byte
	if err := db.QueryRow("SELECT sealed_secret FROM opds_keys WHERE id=?", key.ID).Scan(&sealed); err != nil || len(sealed) == 0 || bytes.Contains(sealed, []byte(key.Secret)) {
		t.Fatal("expected encrypted device key")
	}
	if !key.CanCopy || !strings.Contains(copyKey("reader", body, 200), key.Secret) {
		t.Fatal("could not copy original device key")
	}
	manage("admin", "DELETE", body, 404)
	feed(key.Secret, true, 200, true)
	feed(key.Secret, false, 200, true)
	checkURL := func(secret string, status int) {
		t.Helper()
		r := httptest.NewRequest("HEAD", "/opds/"+secret+"/libraries", nil)
		// A cached header must not override an invalid or revoked URL credential.
		r.Header.Set("Authorization", "Bearer "+key.Secret)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("device URL status: got %d, want %d", w.Code, status)
		}
	}
	checkURL(key.Secret, 200)
	checkURL(opdsKeyPrefix+token(), 401)
	checkURL(opdsKeyPrefix+"short", 401)
	local := s.state.Users["one"]
	s.state.Users["one"] = User{Username: "reader@example.org", Source: "ldap", LibraryIDs: []int64{1}}
	s.state.LDAP = LDAPConfig{Enabled: true, Domain: "EXAMPLE.ORG"}
	feed(key.Secret, false, 200, true)
	s.state.LDAP.Domain = "other.org"
	feed(key.Secret, true, 401, false)
	s.state.Users["one"] = local
	r := httptest.NewRequest("GET", "/api/opds/keys", nil)
	r.Header.Set("Authorization", "Bearer "+key.Secret)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("key allowed on web API")
	}
	u := s.state.Users["one"]
	u.LibraryIDs = nil
	s.state.Users["one"] = u
	feed(key.Secret, true, 200, false)
	u.Disabled = true
	s.state.Users["one"] = u
	feed(key.Secret, false, 401, false)
	u.Disabled = false
	s.state.Users["one"] = u
	manage("reader", "DELETE", body, 200)
	copyKey("reader", body, 404)
	feed(key.Secret, true, 401, false)
	feed(key.Secret, false, 401, false)
	checkURL(key.Secret, 401)
}

func testDeviceCipher(t *testing.T) cipher.AEAD {
	t.Helper()
	aead, err := loadDeviceCipher(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return aead
}

func TestLegacyDeviceKeyCopy(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	secret := opdsKeyPrefix + token()
	digest := sha256.Sum256([]byte(secret))
	if _, err := db.Exec(`ALTER TABLE opds_keys DROP COLUMN sealed_secret;
		PRAGMA user_version=15;
		INSERT INTO readers(id,public_key) VALUES(1,'owner');
		INSERT INTO opds_keys(id,reader_id,name,digest,created_ms) VALUES(1,1,'cantook',?,0)`, digest[:]); err != nil {
		t.Fatal(err)
	}
	db.Close()
	open := func() *Server {
		t.Helper()
		db, err := openStorage(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		aead, err := loadDeviceCipher(dir)
		if err != nil {
			t.Fatal(err)
		}
		return &Server{db: db, deviceCipher: aead, state: State{Users: map[string]User{"owner": {Source: "local"}}}}
	}
	s := open()
	copyKey := func(original string, want int) {
		t.Helper()
		body := fmt.Sprintf(`{"ID":1,"Secret":%q}`, original)
		w := httptest.NewRecorder()
		s.copyDeviceKey(w, httptest.NewRequest("POST", "/api/opds/keys/copy", strings.NewReader(body)), Session{readerID: "owner"})
		if w.Code != want || strings.Contains(w.Body.String(), secret) != (want == 200) {
			t.Fatalf("unexpected copy response, status %d, want %d", w.Code, want)
		}
	}
	if session, err := s.opdsKeyLogin(httptest.NewRequest("GET", "/opds", nil), secret); err != nil || session.readerID != "owner" {
		t.Fatal("migration invalidated the legacy key")
	}
	copyKey("", 409)
	copyKey("incorrect", 400)
	copyKey("", 409)
	copyKey(secret, 200)
	s.db.Close()
	s = open()
	copyKey("", 200)
	s.deviceCipher = testDeviceCipher(t)
	copyKey("", 409)
}
