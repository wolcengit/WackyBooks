package server

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const opdsKeyPrefix = "wb_opds_"

type opdsKey struct {
	ID      int64
	Name    string
	Created time.Time
	Secret  string `json:",omitempty"`
}

func (s *Server) opdsKeys(w http.ResponseWriter, r *http.Request, session Session) {
	switch r.Method {
	case http.MethodGet:
		keys := []opdsKey{}
		err := readRowsContext(r.Context(), s.db, `SELECT k.id,k.name,k.created_ms FROM opds_keys k JOIN readers r ON r.id=k.reader_id WHERE r.public_key=? ORDER BY k.id DESC`, func(rows *sql.Rows) error {
			var key opdsKey
			var created int64
			if err := rows.Scan(&key.ID, &key.Name, &created); err != nil {
				return err
			}
			key.Created = fromMillis(created)
			keys = append(keys, key)
			return nil
		}, session.readerID)
		if err != nil {
			storageError(w, err)
			return
		}
		reply(w, keys)
	case http.MethodPost:
		var in struct{ Name string }
		if !decode(w, r, &in) {
			return
		}
		name := strings.TrimSpace(in.Name)
		if name == "" || utf8.RuneCountInString(name) > 60 || strings.ContainsFunc(name, unicode.IsControl) {
			fail(w, 400, "设备名称须为 1 到 60 个字符")
			return
		}
		tx, err := s.db.BeginTx(r.Context(), nil)
		if err != nil {
			storageError(w, err)
			return
		}
		defer tx.Rollback()
		owner, err := ensureReader(tx, session.readerID)
		if err != nil {
			storageError(w, err)
			return
		}
		key := opdsKey{Name: name, Created: time.Now().UTC(), Secret: opdsKeyPrefix + token()}
		digest := sha256.Sum256([]byte(key.Secret))
		err = tx.QueryRow(`INSERT INTO opds_keys(reader_id,name,digest,created_ms)
   SELECT ?,?,?,? WHERE (SELECT COUNT(*) FROM opds_keys WHERE reader_id=?)<20
   ON CONFLICT(reader_id,name) DO NOTHING RETURNING id`, owner, name, digest[:], key.Created.UnixMilli(), owner).Scan(&key.ID)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 409, "设备名称已存在或已达到 20 个密钥上限")
			return
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			storageError(w, err)
			return
		}
		reply(w, key)
	case http.MethodDelete:
		var in struct{ ID int64 }
		if !decode(w, r, &in) {
			return
		}
		err := s.db.QueryRowContext(r.Context(), `DELETE FROM opds_keys WHERE id=? AND reader_id=(SELECT id FROM readers WHERE public_key=?) RETURNING id`, in.ID, session.readerID).Scan(&in.ID)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "密钥不存在")
			return
		}
		if err != nil {
			storageError(w, err)
			return
		}
		reply(w, true)
	}
}

func (s *Server) opdsKeyLogin(r *http.Request, key string) (Session, error) {
	if !strings.HasPrefix(key, opdsKeyPrefix) || len(key) != len(opdsKeyPrefix)+64 {
		return Session{}, nil
	}
	digest := sha256.Sum256([]byte(key))
	var owner string
	err := s.db.QueryRowContext(r.Context(), `SELECT r.public_key FROM opds_keys k JOIN readers r ON r.id=k.reader_id WHERE k.digest=?`, digest[:]).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, nil
	}
	if err != nil {
		return Session{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Only the built-in Admin has the empty reader ID. External roles are session-only.
	if owner == "" && s.state.Password != "" {
		return Session{Admin: true, Source: "apikey"}, nil
	}
	u, ok := s.state.Users[owner]
	if !ok || u.Disabled || u.Source == "oidc" && !s.state.OIDC.Enabled {
		return Session{}, nil
	}
	if u.Source == "ldap" && (!s.state.LDAP.Enabled || s.state.LDAP.checkLoginName(u.Username) != nil) {
		return Session{}, nil
	}
	return Session{readerID: owner, Source: "apikey", Admin: u.isAdmin(false)}, nil
}
