package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/go-ldap/ldap/v3"
)

func TestLDAPConfig(t *testing.T) {
	c, err := loadLDAPConfig([]byte(`{"Enabled":true,"URL":"ldap://localhost:1389","PlainLDAP":true,"UserFilter":"(&(uid={user})(mail={username})(dc={domain}))","BaseDN":"dc=org","IDAttribute":"entryUUID"}`))
	if err != nil || c.Mode != ldapBindDN || c.Host != "localhost" || c.Port != 1389 || c.SecurityProtocol != ldapPlain || c.TimeoutSeconds != 8 || !c.AttributesInBind || c.IDAttribute != "entryUUID" || c.validate() != nil {
		t.Fatal("legacy settings conversion failed", err)
	}
	if got, _ := ldapTemplate(c.Filter, "reader@example.org", ldap.EscapeFilter); got != "(&(uid=reader)(mail=reader@example.org)(dc=example.org))" {
		t.Fatal(got)
	}
	if got, _ := ldapTemplate("(|(uid=%s)(cn=%[1]s))", "a*%s", ldap.EscapeFilter); got != `(|(uid=a\2a%s)(cn=a\2a%s))` {
		t.Fatal(got)
	}
	if got, _ := ldapTemplate("cn=%s,dc=test", "a,b", ldap.EscapeDN); got != `cn=a\,b,dc=test` {
		t.Fatal(got)
	}
	for _, bad := range []func(*LDAPConfig){
		func(v *LDAPConfig) { v.Host = "ldap://host" },
		func(v *LDAPConfig) { v.Port = 65536 },
		func(v *LDAPConfig) { v.TimeoutSeconds = 61 },
		func(v *LDAPConfig) { v.Filter = "(uid=*)" },
		func(v *LDAPConfig) { v.Filter = "(uid=%s" },
		func(v *LDAPConfig) { v.Mode = ldapDirect; v.UserDN = "cn=constant,dc=test" },
		func(v *LDAPConfig) { v.GroupsEnabled = true },
		func(v *LDAPConfig) { v.AdminFilter = "(bad" },
	} {
		v := c
		bad(&v)
		if v.validate() == nil {
			t.Errorf("invalid config accepted: %+v", v)
		}
	}
	tlsConfig := c
	tlsConfig.SecurityProtocol, tlsConfig.CA = ldapTLS, "invalid"
	if _, err := tlsConfig.tlsConfig(); err == nil {
		t.Fatal("invalid CA accepted")
	}
	upn := c
	upn.Mode, upn.UserDN = ldapDirect, "%s"
	if err := upn.validate(); err != nil {
		t.Fatal(err)
	}
	if c.checkLoginName("reader") != nil {
		t.Fatal("short login rejected")
	}
	c.Domain = "example.org"
	if c.checkLoginName("reader@EXAMPLE.ORG") != nil {
		t.Fatal("domain case mismatch")
	}
	for _, name := range []string{"reader", "@example.org", "reader@@example.org", "reader@other.org"} {
		if !errors.Is(c.checkLoginName(name), errLDAPCredentials) {
			t.Fatal("accepted", name)
		}
	}
	if _, err := c.authenticate(t.Context(), "reader@example.org", ""); !errors.Is(err, errLDAPCredentials) {
		t.Fatal("empty password accepted")
	}
}

func TestLDAPSettingsRoundTrip(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Server{db: db, sessions: map[string]Session{"ldap": {Source: "ldap"}, "local": {Source: "local"}}}
	s.state.LDAP = LDAPConfig{Host: "localhost", Enabled: true, BindDN: "cn=service,dc=test", BindPassword: " test ", UserBase: "dc=test"}
	s.state.LDAP.defaults()
	w := httptest.NewRecorder()
	s.ldapSettings(w, httptest.NewRequest("GET", "/api/ldap", nil))
	var settings ldapSettings
	if err := json.Unmarshal(w.Body.Bytes(), &settings); err != nil || !settings.HasBindPassword || settings.BindPassword != "" {
		t.Fatal("password not masked")
	}
	save := func(status int) {
		t.Helper()
		body, err := json.Marshal(settings)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		s.ldapSettings(w, httptest.NewRequest("POST", "/api/ldap", strings.NewReader(string(body))))
		if w.Code != status {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	settings.Domain = " @example.org "
	save(200)
	state, err := loadSettings(db)
	if err != nil || state.LDAP.Domain != "example.org" || state.LDAP.BindPassword != " test " || state.LDAP != s.state.LDAP || len(s.sessions) != 1 || s.sessions["local"].Source != "local" {
		t.Fatal("settings did not round trip", err)
	}
	settings.Host = "another.example.org"
	save(400)
	settings.Mode, settings.UserDN, settings.UserBase = ldapDirect, "uid=%u,dc=test", ""
	save(200)
	state, err = loadSettings(db)
	if err != nil || state.LDAP.BindDN != "" || state.LDAP.BindPassword != "" || state.LDAP.Mode != ldapDirect {
		t.Fatal("direct bind retained credentials", err)
	}
}

const testUserDN = "cn=reader,ou=people,dc=test"

func TestLDAPBinaryReaderID(t *testing.T) {
	c := LDAPConfig{IDAttribute: "objectGUID"}
	raw := []byte{0, 255, 42, 128}
	entry := ldap.NewEntry(testUserDN, map[string][]string{"objectGUID": {string(raw)}})
	id, err := c.readIdentity(nil, entry)
	want := sha256.Sum256(raw)
	if err != nil || id.readerID != hex.EncodeToString(want[:]) || id.admin {
		t.Fatal("binary reader ID changed", err)
	}
	if _, err := c.readIdentity(nil, ldap.NewEntry(testUserDN, nil)); err == nil {
		t.Fatal("missing reader ID accepted")
	}
}

func TestLDAPAdminCannotChangeLocalPassword(t *testing.T) {
	s := Server{sessions: map[string]Session{
		"directory": {Source: "ldap", Admin: true, readerID: "external", Expires: time.Now().Add(time.Hour)},
	}}
	r := httptest.NewRequest("POST", "/api/password", strings.NewReader("{}"))
	r.AddCookie(&http.Cookie{Name: "wacky_session", Value: "directory"})
	w := httptest.NewRecorder()
	s.api(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "LDAP") {
		t.Fatalf("unexpected password response %d", w.Code)
	}
}

// Check the wire sequence as well as the final identity. Only loopback is used.
func TestLDAPBindStages(t *testing.T) {
	for _, tc := range []struct {
		name, steps string
		want        error
	}{
		{"service49", "service", errLDAPServiceBind},
		{"user49", "service find user", errLDAPCredentials},
		{"search", "service find user read", nil},
		{"anonymous", "find user read", nil},
		{"attributesInBind", "service find user", nil},
		{"ambiguous", "service find", errLDAPCredentials},
		{"direct", "user read", nil},
		{"directUPN", "upn find user read", nil},
		{"directDenied", "user read", errLDAPCredentials},
		{"groupDenied", "user read group", errLDAPCredentials},
		{"groupAdmin", "user read group admin", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			listener.SetDeadline(time.Now().Add(3 * time.Second))
			c := LDAPConfig{Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, TimeoutSeconds: 3, SecurityProtocol: ldapPlain, UserBase: "ou=people,dc=test", BindDN: "cn=service,dc=test", BindPassword: " test ", AttributesInBind: tc.name == "attributesInBind"}
			c.defaults()
			if tc.name == "anonymous" {
				c.BindDN, c.BindPassword = "", ""
			}
			if strings.HasPrefix(tc.name, "direct") || strings.HasPrefix(tc.name, "group") {
				c.Mode, c.UserDN, c.UserBase = ldapDirect, "cn=%s,ou=people,dc=test", ""
				if tc.name == "directUPN" {
					c.UserDN, c.UserBase = "%s@example.org", "ou=people,dc=test"
				}
			}
			if strings.HasPrefix(tc.name, "group") {
				c.GroupsEnabled, c.GroupDN, c.GroupFilter, c.AdminFilter = true, "ou=groups,dc=test", "(cn=readers)", "(uid=reader)"
			}
			type result struct {
				identity ldapIdentity
				err      error
			}
			done := make(chan result, 1)
			ctx := t.Context()
			go func() { id, err := c.authenticate(ctx, "reader", "reader-test"); done <- result{id, err} }()
			conn, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(3 * time.Second))
			for _, step := range strings.Fields(tc.steps) {
				req, err := ber.ReadPacket(conn)
				if err != nil {
					t.Fatal(step, err)
				}
				op := req.Children[1]
				send := func(tag ber.Tag, fields ...*ber.Packet) {
					t.Helper()
					msg := ber.NewSequence("")
					msg.AppendChild(req.Children[0])
					resp := ber.Encode(ber.ClassApplication, ber.TypeConstructed, tag, nil, "")
					for _, field := range fields {
						resp.AppendChild(field)
					}
					msg.AppendChild(resp)
					if _, err := conn.Write(msg.Bytes()); err != nil {
						t.Fatal(err)
					}
				}
				octet := func(s string) *ber.Packet {
					return ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, s, "")
				}
				code := 0
				tag := ber.Tag(ldap.ApplicationBindResponse)
				switch step {
				case "user", "service", "upn":
					dn, pw := testUserDN, "reader-test"
					if step == "service" {
						dn, pw = c.BindDN, c.BindPassword
					}
					if step == "upn" {
						dn = "reader@example.org"
					}
					if op.Tag != ldap.ApplicationBindRequest || op.Children[1].Value != dn || op.Children[2].Data.String() != pw {
						t.Fatal("unexpected bind", step)
					}
					if tc.name == step+"49" {
						code = ldap.LDAPResultInvalidCredentials
					}
				default:
					tag = ldap.ApplicationSearchResultDone
					base, scope, want := testUserDN, int64(ldap.ScopeBaseObject), "(uid=reader)"
					if step == "find" {
						base, scope = c.UserBase, ldap.ScopeWholeSubtree
					}
					if step == "group" {
						base, scope, want = c.GroupDN, ldap.ScopeWholeSubtree, "(&(cn=readers)(member="+testUserDN+"))"
					}
					if op.Tag != ldap.ApplicationSearchRequest || op.Children[0].Value != base || op.Children[1].Value != scope || op.Children[4].Value != int64(3) {
						t.Fatal("invalid search", step)
					}
					if filter, err := ldap.DecompileFilter(op.Children[6]); err != nil || filter != want {
						t.Fatalf("filter %q, want %q: %v", filter, want, err)
					}
					if tc.name != "directDenied" && !(tc.name == "groupDenied" && step == "group") {
						send(ldap.ApplicationSearchResultEntry, octet(testUserDN), ber.NewSequence(""))
					}
					if tc.name == "ambiguous" {
						send(ldap.ApplicationSearchResultEntry, octet("cn=other,dc=test"), ber.NewSequence(""))
					}
				}
				send(tag, ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, code, ""), octet(""), octet(""))
			}
			got := <-done
			if !errors.Is(got.err, tc.want) {
				t.Fatalf("got %v, want %v", got.err, tc.want)
			}
			if tc.want == nil {
				key := sha256.Sum256([]byte("ldap-dn\x00" + testUserDN))
				if got.identity.readerID != hex.EncodeToString(key[:]) || got.identity.admin != (tc.name == "groupAdmin") {
					t.Fatal("wrong identity or role")
				}
			}
		})
	}
}
