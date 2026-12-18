package server

// 本文件处理本地账户、LDAP 账户的登录及登录名解析。
import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// Never send an existing local account's password to a directory, even
// when that account is disabled or the password is incorrect.
func (state *State) loginSource(name string) (string, User, bool) {
	if strings.EqualFold(name, "Admin") {
		return "", User{}, false
	}
	id, user := state.localUser(name)
	return id, user, id == "" && state.LDAP.Enabled
}

// login 验证账户凭据并创建带安全属性的会话 Cookie。
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if !decode(w, r, &in) {
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	if in.Username == "" {
		in.Username = "Admin"
	}
	localID, local, directoryLogin := s.state.loginSource(in.Username)
	provider := "local"
	if directoryLogin {
		provider = "ldap"
	}
	logFields(w, slog.String("provider", provider))
	session := Session{Username: in.Username, Admin: !directoryLogin && strings.EqualFold(in.Username, "Admin")}
	if session.Admin {
		session.Username = "Admin"
		session.Source = "local"
		if len(in.Password) > 72 {
			fail(w, 400, "密码不能超过 72 字节")
			return
		}
		if s.state.Password == "" {
			if len(in.Password) < 8 {
				fail(w, 400, "密码至少需要 8 字节")
				return
			}
			if !s.update(w, func(next *State) error { next.Password = passwordHash(in.Password, token()); return nil }) {
				return
			}
		} else if !checkPassword(in.Password, s.state.Password) {
			fail(w, 401, "用户名或密码错误")
			return
		}
	} else if localID != "" {
		if local.Disabled || len(in.Password) > 72 || !checkPassword(in.Password, local.PasswordHash) {
			fail(w, 401, "用户名或密码错误")
			return
		}
		session.Username, session.Source, session.readerID = local.Username, local.Source, localID
		session.Admin = local.isAdmin()
	} else if directoryLogin {
		config := s.state.LDAP
		if !config.Enabled || len(in.Username) > 512 || len(in.Password) > 4096 {
			fail(w, 401, "用户名或密码错误")
			return
		}
		s.mu.Unlock()
		identity, err := config.authenticate(r.Context(), in.Username, in.Password)
		s.mu.Lock()
		if config != s.state.LDAP {
			fail(w, 503, "LDAP 配置已更新，请重新登录")
			return
		}
		if errors.Is(err, errLDAPCredentials) {
			fail(w, 401, "用户名或密码错误")
			return
		}
		if err != nil {
			logFailure(w, "ldap_authenticate", err)
			fail(w, 503, "LDAP 登录暂不可用")
			return
		}
		if !s.registerLDAP(w, identity.readerID, in.Username) {
			return
		}
		session.readerID, session.Source = identity.readerID, "ldap"
		session.Admin = s.state.Users[identity.readerID].isAdmin()
	} else {
		fail(w, 401, "用户名或密码错误")
		return
	}
	now := time.Now()
	for id, other := range s.sessions {
		if !now.Before(other.Expires) {
			delete(s.sessions, id)
		}
	}
	if previous, err := r.Cookie("wacky_session"); err == nil {
		delete(s.sessions, previous.Value)
	}
	id := token()
	session.Expires = now.Add(24 * time.Hour)
	s.sessions[id] = session
	cookie(w, r, id, 86400, false)
	reply(w, struct {
		Session
		Version string
	}{session, appVersion})
}
