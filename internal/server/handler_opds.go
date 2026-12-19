package server

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	opdsBookRoute    = "/opds/book/{id}/{action}"
	opdsKeyBookRoute = "/opds/{key}/book/{id}/{action}"
)

func (s *Server) registerOPDS(mux *http.ServeMux) {
	mux.HandleFunc("/opds", s.opds)
	mux.HandleFunc("/opds/", s.opds)
	mux.HandleFunc(opdsBookRoute, s.opds)
	mux.HandleFunc(opdsKeyBookRoute, s.opds)
}

func isOPDSBookRequest(r *http.Request) bool {
	return r.Pattern == opdsBookRoute || r.Pattern == opdsKeyBookRoute
}

// OPDS is read-only: never initialize Admin, provision accounts or create web sessions.
// Check passwords outside the state lock, then recheck the account before granting access.
func (s *Server) opdsLogin(r *http.Request) (Session, error) {
	if scheme, key, ok := strings.Cut(r.Header.Get("Authorization"), " "); ok && strings.EqualFold(scheme, "Bearer") {
		return s.opdsKeyLogin(r, key)
	}
	name, password, ok := r.BasicAuth()
	name = strings.TrimSpace(name)
	if !ok || name == "" || password == "" || len(name) > 512 || len(password) > 4096 {
		return Session{}, nil
	}
	if strings.EqualFold(name, "apikey") && strings.HasPrefix(password, opdsKeyPrefix) {
		return s.opdsKeyLogin(r, password)
	}
	s.mu.Lock()
	id, user, directoryLogin := s.state.loginSource(name)
	cfg, hash := s.state.LDAP, s.state.Password
	s.mu.Unlock()
	if directoryLogin {
		identity, err := cfg.authenticate(r.Context(), name, password)
		if errors.Is(err, errLDAPCredentials) {
			return Session{}, nil
		}
		if err != nil {
			return Session{}, err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		u := s.state.Users[identity.readerID]
		if s.state.LDAP != cfg || u.Source != "ldap" || u.Disabled {
			return Session{}, nil
		}
		return Session{readerID: identity.readerID, Source: "ldap", Admin: u.isAdmin()}, nil
	}
	if len(password) > 72 {
		return Session{}, nil
	}
	admin := strings.EqualFold(name, "Admin")
	if !admin {
		hash = user.PasswordHash
		if user.Disabled {
			hash = ""
		}
	}
	if !checkPassword(password, hash) {
		return Session{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if admin {
		if s.state.Password != hash {
			return Session{}, nil
		}
	} else if u := s.state.Users[id]; u.Disabled || u.Source != "local" || u.PasswordHash != hash {
		return Session{}, nil
	}
	return Session{Admin: admin || s.state.Users[id].isAdmin(), readerID: id, Source: "local"}, nil
}

func (s *Server) opds(out http.ResponseWriter, r *http.Request) {
	started := time.Now()
	w := &statusResponseWriter{ResponseWriter: out}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Request-ID", strconv.FormatUint(requestSequence.Add(1), 10))
	operation, role := "/opds", "anonymous"
	var id int64
	defer func() { w.logRequest(r, operation, role, id, 0, time.Since(started)) }()
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// A key in the path determines the reader even when a client also sends
	// cached credentials. Keep it out of the operation logged below.
	path, base := r.URL.Path, "/opds"
	key := r.PathValue("key")
	if key == "" && strings.HasPrefix(path, "/opds/"+opdsKeyPrefix) {
		key, _, _ = strings.Cut(strings.TrimPrefix(path, "/opds/"), "/")
	}
	var session Session
	var err error
	if key != "" {
		w.Header().Set("Referrer-Policy", "no-referrer")
		session, err = s.opdsKeyLogin(r, key)
		base += "/" + key
		path = "/opds" + strings.TrimPrefix(path, base)
	} else {
		session, err = s.opdsLogin(r)
	}
	if err != nil {
		logFailure(w, "opds_authenticate", err)
		http.Error(w, "Authentication unavailable", 503)
		return
	}
	if session.Source == "" {
		w.Header().Set("WWW-Authenticate", `Basic realm="WackyBooks", charset="UTF-8"`)
		http.Error(w, "Authentication required", 401)
		return
	}
	role = "reader"
	if session.Admin {
		role = "admin"
	}
	if isOPDSBookRequest(r) {
		id, err = strconv.ParseInt(r.PathValue("id"), 10, 64)
		s.mu.Lock()
		b, ok := s.accessibleBook(session, id)
		s.mu.Unlock()
		if err != nil || !ok || opdsMedia[b.Format] == "" {
			http.NotFound(w, r)
			return
		}
		switch r.PathValue("action") {
		case "cover":
			operation = "/opds/cover"
		case "download." + b.Format:
			operation = "/opds/download"
			r.SetPathValue("action", "download")
		default:
			http.NotFound(w, r)
			return
		}
		logFields(w, slog.Int64("library_id", b.Library), slog.String("format", b.Format))
		serveBook(w, r, b)
		return
	}
	switch path {
	case "/opds", "/opds/", "/opds/libraries", "/opds/books", "/opds/favorites", "/opds/search":
		operation = path
		s.opdsCatalog(w, r, session, base, strings.TrimSuffix(path, "/"))
	case "/opds/search.xml":
		operation = path
		opdsSearchDescription(w, r, base)
	default:
		http.NotFound(w, r)
	}
}
