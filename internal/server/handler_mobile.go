package server

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// The browser displays a code after OIDC verification. Only the originating
// WebView has the verifier. Neither browser receives the other's session cookie.
type mobileGrant struct {
	sessionID, code string
	expires         time.Time
	attempts        int
}

func (s *Server) finishMobileLogin(w http.ResponseWriter, challenge, id string) {
	now := time.Now()
	if s.handoffs == nil {
		s.handoffs = make(map[string]mobileGrant)
	}
	for key, g := range s.handoffs {
		if !now.Before(g.expires) {
			delete(s.sessions, g.sessionID)
			delete(s.handoffs, key)
		}
	}
	if len(s.handoffs) >= 512 {
		delete(s.sessions, id)
		fail(w, 429, "请稍后重试")
		return
	}
	if prev, ok := s.handoffs[challenge]; ok {
		delete(s.sessions, prev.sessionID)
	}
	code := strings.ToUpper(token()[:8])
	s.handoffs[challenge] = mobileGrant{sessionID: id, code: code, expires: now.Add(3 * time.Minute)}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	fmt.Fprintf(w, `<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><title>WackyBooks</title><h2>返回 WackyBooks 应用</h2><p><a href="wackybooks://oidc?challenge=%s&amp;code=%s">打开应用完成登录</a></p><p>请在刚才发起登录的应用中输入以下验证码，3 分钟内有效。</p><h1>%s</h1><p>请勿将验证码提供给他人。若这不是你的操作，请关闭页面。</p>`, challenge, code, code)
}
func (s *Server) redeemMobileLogin(w http.ResponseWriter, r *http.Request) {
	var in struct{ Verifier, Code string }
	if !decode(w, r, &in) {
		return
	}
	sum := sha256.Sum256([]byte(in.Verifier))
	key := hex.EncodeToString(sum[:])
	g, ok := s.handoffs[key]
	session, valid := s.sessions[g.sessionID]
	if !ok || !valid || !time.Now().Before(g.expires) || !time.Now().Before(session.Expires) || !s.state.OIDC.Enabled {
		fail(w, 400, "登录已过期，请重新登录")
		return
	}
	if !strings.EqualFold(g.code, in.Code) {
		g.attempts++
		s.handoffs[key] = g
		if g.attempts >= 5 {
			delete(s.handoffs, key)
			delete(s.sessions, g.sessionID)
		}
		fail(w, 400, "验证码不正确")
		return
	}
	delete(s.handoffs, key)
	if old, err := r.Cookie("wacky_session"); err == nil {
		delete(s.sessions, old.Value)
	}
	cookie(w, r, g.sessionID, 86400, strings.HasPrefix(s.state.OIDC.RedirectURL, "https://"))
	reply(w, true)
}

type playbackGrant struct {
	parent  string
	expires time.Time
}

func (s *Server) issuePlayback(w http.ResponseWriter, parent string) {
	if s.playback == nil {
		s.playback = make(map[string]playbackGrant)
	}
	now := time.Now()
	for id, g := range s.playback {
		if !now.Before(g.expires) || !now.Before(s.sessions[g.parent].Expires) {
			delete(s.playback, id)
		}
	}
	if len(s.playback) >= 4096 {
		fail(w, 429, "播放设备过多")
		return
	}
	key := token()
	s.playback[key] = playbackGrant{parent, now.Add(20 * time.Minute)}
	reply(w, map[string]string{"token": key, "readerKey": progressKey(s.sessions[parent])})
}
func (s *Server) playbackSession(r *http.Request) Session {
	switch r.Method + " " + r.URL.Path {
	case "GET /api/progress":
		if r.URL.Query().Get("kind") != "track" {
			return Session{}
		}
	case "POST /api/audio/progress":
		if r.URL.Query().Get("sync") != "1" {
			return Session{}
		}
	case "GET /api/audio/file", "HEAD /api/audio/file":
		if r.URL.Query().Has("download") {
			return Session{}
		}
	case "GET /api/audio":
		if r.URL.Query().Get("view") != "tracks" {
			return Session{}
		}
	default:
		return Session{}
	}
	grant := s.playback[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	if !time.Now().Before(grant.expires) {
		return Session{}
	}
	return s.sessions[grant.parent]
}
