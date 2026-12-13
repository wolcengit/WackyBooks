package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-ldap/ldap/v3"
)

type ldapSettings struct {
	LDAPConfig
	HasBindPassword   bool
	ClearBindPassword bool
	TestUsername      string `json:",omitempty"`
	TestPassword      string `json:",omitempty"`
}

func (in ldapSettings) config(previous LDAPConfig) LDAPConfig {
	c := in.LDAPConfig
	for _, field := range []*string{&c.Host, &c.CA, &c.BindDN, &c.UserBase, &c.UserDN, &c.Filter, &c.IDAttribute, &c.Domain, &c.AdminFilter, &c.GroupDN, &c.GroupFilter, &c.GroupMemberUID, &c.UserUID} {
		*field = strings.TrimSpace(*field)
	}
	c.Domain = strings.TrimPrefix(c.Domain, "@")
	if c.Mode == ldapDirect {
		c.BindDN, c.BindPassword, c.AttributesInBind = "", "", false
	} else {
		c.UserDN = ""
		if in.ClearBindPassword {
			c.BindPassword = ""
		} else if c.BindPassword == "" && c.BindDN != "" && c.BindDN == previous.BindDN &&
			c.Host == previous.Host && c.Port == previous.Port && c.SecurityProtocol == previous.SecurityProtocol && c.CA == previous.CA {
			c.BindPassword = previous.BindPassword
		}
	}
	return c
}

func (c LDAPConfig) test(r *http.Request, name, password string) error {
	if name != "" || password != "" {
		if name == "" || password == "" {
			return errors.New("请同时填写测试账号和密码")
		}
		_, err := c.authenticate(r.Context(), name, password)
		return err
	}
	conn, err := c.dial(r.Context())
	if err != nil {
		return err
	}
	defer conn.Close()
	if c.Mode == ldapDirect {
		return nil
	}
	if err := c.bindService(conn); err != nil {
		return err
	}
	rows, err := c.search(conn, c.UserBase, ldap.ScopeBaseObject, "(objectClass=*)", 1)
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return errors.New("无法读取用户搜索基准 DN，请检查目录权限")
	}
	return nil
}

func (s *Server) ldapSettings(w http.ResponseWriter, r *http.Request) {
	before := s.state.LDAP
	if r.Method == http.MethodGet {
		out := ldapSettings{LDAPConfig: before, HasBindPassword: before.BindPassword != ""}
		out.BindPassword = ""
		out.defaults()
		reply(w, out)
		return
	}
	var in ldapSettings
	if !decode(w, r, &in) {
		return
	}
	config := in.config(before)
	if r.URL.Path == "/api/ldap/test" {
		name := strings.TrimSpace(in.TestUsername)
		if name != "" {
			if id, _ := s.state.localUser(name); id != "" || strings.EqualFold(name, "Admin") {
				fail(w, 400, "此登录名由本地账号使用，请换用 LDAP 登录名")
				return
			}
		}
		s.mu.Unlock()
		defer s.mu.Lock()
		if err := config.test(r, name, in.TestPassword); err != nil {
			logFailure(w, "ldap_test", err)
			fail(w, 400, err.Error())
			return
		}
		reply(w, true)
		return
	}
	if config.Enabled {
		if err := config.validate(); err != nil {
			fail(w, 400, err.Error())
			return
		}
		if _, err := config.tlsConfig(); err != nil {
			fail(w, 400, err.Error())
			return
		}
	}
	if s.update(w, func(next *State) error { next.LDAP = config; return nil }) {
		if config != before {
			for id, session := range s.sessions {
				if session.Source == "ldap" {
					delete(s.sessions, id)
				}
			}
		}
		reply(w, true)
	}
}
