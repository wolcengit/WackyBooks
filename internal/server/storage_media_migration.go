package server

import (
	"database/sql"
	"os"
	"strings"
)

// Old music libraries also accepted M4B, including virtual CUE tracks.
const retiredTracks = `kind='audiobook' OR lower(substr(path,-4))='.m4b'
 OR library_id IN (SELECT id FROM libraries WHERE kind='audiobook')`

// VACUUM INTO includes committed WAL data and must run outside the migration
// transaction. Use a private, unique file so a retry never replaces a backup.
func backupBeforeMediaRemoval(db *sql.DB, dir string) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version < 12 || version > 20 {
		return nil
	}
	var needed bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM libraries WHERE kind='audiobook'
 OR (kind='mixed' AND instr(lower(formats),'m4b')>0))
 OR EXISTS(SELECT 1 FROM audio_tracks WHERE ` + retiredTracks + `)`).Scan(&needed); err != nil || !needed {
		return err
	}
	f, err := os.CreateTemp(dir, "state-before-v21-*.sqlite")
	if err != nil {
		return err
	}
	if err = f.Close(); err == nil {
		_, err = db.Exec("VACUUM INTO ?", f.Name())
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

func retireAudiobooks(tx *sql.Tx) error {
	// An empty formats string historically enables all non-audio formats.
	// Remove mixed libraries that would otherwise silently expand their scope.
	rows, err := tx.Query("SELECT id,kind,formats FROM libraries WHERE instr(lower(formats),'m4b')>0")
	if err != nil {
		return err
	}
	type change struct {
		id            int64
		kind, formats string
	}
	var changes []change
	for rows.Next() {
		var c change
		if err := rows.Scan(&c.id, &c.kind, &c.formats); err != nil {
			rows.Close()
			return err
		}
		c.formats = strings.Join(filterLibraryFormats(strings.Split(c.formats, ",")), ",")
		changes = append(changes, c)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range changes {
		if c.kind == "mixed" && c.formats == "" {
			if _, err := tx.Exec("DELETE FROM libraries WHERE id=?", c.id); err != nil {
				return err
			}
		} else if _, err := tx.Exec("UPDATE libraries SET formats=? WHERE id=?", c.formats, c.id); err != nil {
			return err
		}
	}
	// Foreign keys remove grants, playback and collection links. Covers can
	// be shared with music, including tracks that are temporarily offline.
	_, err = tx.Exec(`DELETE FROM audio_tracks WHERE ` + retiredTracks + `;
 DELETE FROM libraries WHERE kind='audiobook';
 DELETE FROM audio_covers WHERE hash NOT IN (SELECT artwork FROM audio_tracks WHERE artwork<>'');`)
	return err
}
