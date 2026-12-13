package server

import "testing"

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
