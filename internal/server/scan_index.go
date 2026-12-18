package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

type scanCorrection struct {
	updates map[int64]groupUpdate
	change  groupChange
}

type scanIndex struct {
	directories []string
	changed     []string
	removed     []int64
	corrections []scanCorrection
	home        *homeLibrary
}

// catalogMu keeps book IDs and corrections stable while readers and personal
// writes continue against the published index. Only scan code inserts books.
func (s *Server) prepareScan(ctx context.Context, books map[string]Book, libraryID int64) (*scanIndex, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := applyBookRenames(ctx, tx, books, libraryID); err != nil {
		return nil, err
	}
	var nextID int64
	if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(id),0) FROM books").Scan(&nextID); err != nil {
		return nil, err
	}
	for key, b := range books {
		b.ID = 0
		b.setDefaultName()
		if b.Series != "" && !b.supportsSeries() {
			b.Series = ""
		}
		books[key] = b
	}
	plan := &scanIndex{}
	query := "SELECT id,public_key,active,CASE WHEN active THEN metadata END FROM books"
	var args []any
	if libraryID != 0 {
		query += " WHERE library_id=?"
		args = append(args, libraryID)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var id int64
		var active bool
		var old sql.NullString
		if err := rows.Scan(&id, &key, &active, &old); err != nil {
			return nil, err
		}
		b, ok := books[key]
		if !ok {
			if active {
				plan.removed = append(plan.removed, id)
			}
			continue
		}
		b.ID = id
		books[key] = b
		if active {
			metadata, err := b.indexMetadata()
			if err != nil {
				return nil, err
			}
			if old.String == metadata {
				continue
			}
		}
		plan.changed = append(plan.changed, key)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for key, b := range books {
		if b.ID != 0 {
			continue
		}
		nextID++
		b.ID = nextID
		books[key] = b
		plan.changed = append(plan.changed, key)
	}
	if err := planCleanup(ctx, tx, books, func(updates map[int64]groupUpdate, change groupChange) error {
		plan.corrections = append(plan.corrections, scanCorrection{updates, change})
		return nil
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if libraryID != 0 && plan.rebuild() {
		// Chinese collation and grouping can take seconds on a large library.
		// Build against private data, never under the HTTP state lock.
		snapshot := Server{books: make(map[int64]Book, len(books))}
		for _, b := range books {
			snapshot.books[b.ID] = b
		}
		snapshot.rebuildHome(0)
		plan.home = snapshot.home[libraryID]
	}
	return plan, ctx.Err()
}

func (p *scanIndex) rebuild() bool {
	return len(p.changed)+len(p.removed)+len(p.corrections) > 0
}

// TEMP tables belong to this connection. Stage the expensive per-file work
// separately so it never holds a write transaction on the main database.
func (p *scanIndex) stage(ctx context.Context, conn *sql.Conn, books map[string]Book, libraryID int64, audio *audioScan) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if len(p.changed) > 0 {
		if _, err = tx.ExecContext(ctx, `CREATE TEMP TABLE scan_books(id INTEGER PRIMARY KEY,public_key,library_id,metadata,search_text,title,format)`); err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO scan_books VALUES(?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, key := range p.changed {
			b := books[key]
			metadata, terms, err := b.indexFields()
			if err != nil {
				return err
			}
			if _, err = stmt.ExecContext(ctx, b.ID, key, b.Library, metadata, terms, strings.ToLower(b.displayTitle()), b.Format); err != nil {
				return err
			}
		}
	}
	if audio != nil && len(audio.changed) > 0 {
		if err := audio.stage(ctx, tx, libraryID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Server) commitScan(ctx context.Context, plan *scanIndex, books map[string]Book, libraryID int64, audio *audioScan, beforeCommit func() error) error {
	paths, err := json.Marshal(plan.directories)
	if err != nil {
		return err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if len(plan.changed) > 0 || audio != nil && len(audio.changed) > 0 {
		defer conn.ExecContext(context.Background(), "DROP TABLE IF EXISTS temp.scan_books; DROP TABLE IF EXISTS temp.scan_audio")
		if err := plan.stage(ctx, conn, books, libraryID, audio); err != nil {
			return err
		}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if libraryID != 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO library_directories(library_id,paths) VALUES(?,?)
 ON CONFLICT(library_id) DO UPDATE SET paths=excluded.paths WHERE paths<>excluded.paths`, libraryID, string(paths)); err != nil {
			return err
		}
	}
	if len(plan.removed) > 0 {
		ids, err := json.Marshal(plan.removed)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE books SET active=0 WHERE id IN (SELECT value FROM json_each(?))", string(ids)); err != nil {
			return err
		}
	}
	if len(plan.changed) > 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO books(id,public_key,library_id,metadata,search_text,title,format,active)
 SELECT id,public_key,library_id,metadata,search_text,title,format,1 FROM temp.scan_books WHERE true
 ON CONFLICT(public_key) DO UPDATE SET library_id=excluded.library_id,
 metadata=excluded.metadata,search_text=excluded.search_text,title=excluded.title,format=excluded.format,active=1`); err != nil {
			return err
		}
	}
	for _, correction := range plan.corrections {
		if err := writeGroupRename(ctx, tx, correction.updates, correction.change); err != nil {
			return err
		}
	}
	if audio != nil {
		if err := audio.commit(ctx, tx, libraryID); err != nil {
			return err
		}
	} else if libraryID != 0 {
		// A format edit may remove the last audio format from this library.
		if _, err = tx.ExecContext(ctx, "UPDATE audio_tracks SET active=0 WHERE library_id=? AND active=1", libraryID); err != nil {
			return err
		}
	}
	if beforeCommit != nil {
		if err := beforeCommit(); err != nil {
			return err
		}
	}
	// Keep HTTP searches and the in-memory shelf on the same generation.
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := tx.Commit(); err != nil {
		return err
	}
	if libraryID != 0 {
		s.publishScan(plan, books, libraryID)
	}
	return nil
}
