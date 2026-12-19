package server

// 本文件定义 SQLite 表结构及应用配置、用户、授权和读者记录的存取逻辑。
import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// schema 是首次启动时直接创建的当前数据库结构。
const schema = `
CREATE TABLE settings (id INTEGER PRIMARY KEY CHECK(id=1), password TEXT NOT NULL, ldap TEXT NOT NULL, oidc TEXT NOT NULL, books_per_page INTEGER NOT NULL DEFAULT 10, page_sizes TEXT NOT NULL DEFAULT '{}');
CREATE TABLE libraries (id INTEGER PRIMARY KEY, public_key TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL, directory TEXT NOT NULL, formats TEXT NOT NULL DEFAULT '', sequence INTEGER NOT NULL, kind TEXT NOT NULL DEFAULT 'mixed');
CREATE TABLE readers (id INTEGER PRIMARY KEY, public_key TEXT NOT NULL UNIQUE, initialized INTEGER NOT NULL DEFAULT 0);
CREATE TABLE users (id INTEGER PRIMARY KEY REFERENCES readers(id), username TEXT NOT NULL,
    source TEXT NOT NULL, password_hash TEXT NOT NULL, disabled INTEGER NOT NULL,
    role TEXT NOT NULL DEFAULT 'user' CHECK(role IN ('user','admin')));
CREATE TABLE books (id INTEGER PRIMARY KEY, public_key TEXT NOT NULL UNIQUE,
    library_id INTEGER REFERENCES libraries(id) ON DELETE SET NULL, metadata TEXT NOT NULL DEFAULT '{}',
    search_text TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '', format TEXT NOT NULL DEFAULT '',
    active INTEGER NOT NULL DEFAULT 0);
CREATE INDEX books_library ON books(library_id, active);
CREATE TABLE grants (id INTEGER PRIMARY KEY, reader_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE, UNIQUE(reader_id, library_id));
CREATE TABLE reading (id INTEGER PRIMARY KEY, reader_id INTEGER NOT NULL REFERENCES readers(id),
    book_id INTEGER NOT NULL REFERENCES books(id), position INTEGER NOT NULL, opened_ms INTEGER NOT NULL,
    duration_ms INTEGER NOT NULL DEFAULT 0, progress INTEGER, UNIQUE(reader_id, book_id));
CREATE TABLE lists (id INTEGER PRIMARY KEY, reader_id INTEGER NOT NULL REFERENCES readers(id),
    name TEXT NOT NULL, UNIQUE(reader_id, name));
CREATE TABLE favorites (id INTEGER PRIMARY KEY, list_id INTEGER NOT NULL REFERENCES lists(id) ON DELETE CASCADE,
    book_id INTEGER NOT NULL REFERENCES books(id), added_ms INTEGER, sequence INTEGER NOT NULL, UNIQUE(list_id, book_id));
CREATE INDEX favorites_book ON favorites(book_id, list_id);
` + tagSchema + opdsKeySchema + renameSchema + governanceSchema + audioSchema + audioCollectionSchema + directorySchema + `
PRAGMA user_version=22;
`

const directorySchema = `
CREATE TABLE IF NOT EXISTS library_directories (
    library_id INTEGER PRIMARY KEY REFERENCES libraries(id) ON DELETE CASCADE,
    paths TEXT NOT NULL);
`

const renameSchema = `
CREATE TABLE IF NOT EXISTS book_renames (
    book_id INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    kind TEXT NOT NULL, original TEXT NOT NULL, name TEXT NOT NULL,
    PRIMARY KEY(book_id,kind,original));
`

const opdsKeySchema = `
CREATE TABLE IF NOT EXISTS opds_keys (
 id INTEGER PRIMARY KEY AUTOINCREMENT, reader_id INTEGER NOT NULL REFERENCES readers(id) ON DELETE CASCADE,
 name TEXT NOT NULL, digest BLOB NOT NULL UNIQUE, created_ms INTEGER NOT NULL, sealed_secret BLOB, UNIQUE(reader_id,name));
`

const tagSchema = `
CREATE TABLE IF NOT EXISTS tags (id INTEGER PRIMARY KEY AUTOINCREMENT, reader_id INTEGER NOT NULL REFERENCES readers(id),
    name TEXT NOT NULL, UNIQUE(reader_id, name));
CREATE TABLE IF NOT EXISTS book_tags (tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    book_id INTEGER NOT NULL REFERENCES books(id), PRIMARY KEY(tag_id, book_id));
`

// openStorage 创建权限受限的数据库文件并启用外键与繁忙等待。
func openStorage(dir string) (*sql.DB, error) {
	path, err := filepath.Abs(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = file.Chmod(0600); err != nil {
		file.Close()
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	var journalMode string
	if err = db.QueryRow("PRAGMA journal_mode=WAL").Scan(&journalMode); err != nil {
		db.Close()
		return nil, err
	}
	if journalMode != "wal" {
		db.Close()
		return nil, fmt.Errorf("无法启用 SQLite WAL，当前模式为 %s", journalMode)
	}
	if err = backupBeforeMediaRemoval(db, dir); err != nil {
		db.Close()
		return nil, fmt.Errorf("升级前备份数据库失败: %w", err)
	}
	if err = initializeStorage(db); err != nil {
		db.Close()
		return nil, err
	}
	if _, err = db.Exec(readerExtrasSchema + `CREATE INDEX IF NOT EXISTS reading_recent ON reading(reader_id,opened_ms DESC,book_id);
CREATE INDEX IF NOT EXISTS books_active_title ON books(title,id) WHERE active=1;
DROP INDEX IF EXISTS videos_title;
DROP INDEX IF EXISTS videos_title_v2;
DROP INDEX IF EXISTS videos_title_v3;
CREATE INDEX IF NOT EXISTS videos_title_v4 ON books(title,id,library_id) WHERE active=1 AND format IN ` + videoSQL + `;
CREATE INDEX IF NOT EXISTS books_library_title ON books(library_id,title,id) WHERE active=1;`); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// initializeStorage 在同一事务中创建或升级数据库。
func initializeStorage(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	switch version {
	case 23:
		return nil
	case 4:
		if _, err := tx.Exec(`ALTER TABLE settings ADD COLUMN books_per_page INTEGER NOT NULL DEFAULT 10`); err != nil {
			return err
		}
		fallthrough
	case 5:
		legacyFormats := slices.DeleteFunc(slices.Clone(supportedFormats), func(format string) bool { return format == "md" })
		params := make([]any, len(legacyFormats))
		for i, format := range legacyFormats {
			params[i] = format
		}
		markers := strings.TrimSuffix(strings.Repeat("?,", len(params)), ",")
		if _, err := tx.Exec(`UPDATE books SET active=0 WHERE active=1 AND format NOT IN (`+markers+`)`, params...); err != nil {
			return err
		}
		fallthrough
	case 6:
		var hasFormats bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('libraries') WHERE name='formats')`).Scan(&hasFormats); err != nil {
			return err
		}
		if !hasFormats {
			if _, err := tx.Exec(`ALTER TABLE libraries ADD COLUMN formats TEXT NOT NULL DEFAULT ''`); err != nil {
				return err
			}
		}
		fallthrough
	case 7:
		if _, err := tx.Exec(tagSchema); err != nil {
			return err
		}
		fallthrough
	case 8:
		if _, err := tx.Exec(opdsKeySchema); err != nil {
			return err
		}
		fallthrough
	case 9:
		if _, err := tx.Exec(renameSchema); err != nil {
			return err
		}
		fallthrough
	case 10:
		if _, err := tx.Exec(governanceSchema + `PRAGMA user_version=11;`); err != nil {
			return err
		}
		fallthrough
	case 11:
		var hasKind bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('libraries') WHERE name='kind')`).Scan(&hasKind); err != nil {
			return err
		}
		if !hasKind {
			if _, err := tx.Exec(`ALTER TABLE libraries ADD COLUMN kind TEXT NOT NULL DEFAULT 'mixed'`); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(audioSchema + `PRAGMA user_version=12;`); err != nil {
			return err
		}
		fallthrough
	case 12:
		if _, err := tx.Exec(audioCollectionSchema + `PRAGMA user_version=13;`); err != nil {
			return err
		}
		fallthrough
	case 13:
		var hasRole bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('users') WHERE name='role')`).Scan(&hasRole); err != nil {
			return err
		}
		if !hasRole {
			if _, err := tx.Exec(`ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT 'user' CHECK(role IN ('user','admin'))`); err != nil {
				return err
			}
		}
		fallthrough
	case 14:
		if _, err := tx.Exec(`UPDATE users SET role='user' WHERE role=''; PRAGMA user_version=15;`); err != nil {
			return err
		}
		fallthrough
	case 15:
		var hasSecret bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('opds_keys') WHERE name='sealed_secret')`).Scan(&hasSecret); err != nil {
			return err
		}
		if !hasSecret {
			if _, err := tx.Exec(`ALTER TABLE opds_keys ADD COLUMN sealed_secret BLOB`); err != nil {
				return err
			}
		}
		fallthrough
	case 16:
		var hasDeleted bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('metadata_changes') WHERE name='deleted')`).Scan(&hasDeleted); err != nil {
			return err
		}
		if !hasDeleted {
			if _, err := tx.Exec(`ALTER TABLE metadata_changes ADD COLUMN deleted INTEGER NOT NULL DEFAULT 0`); err != nil {
				return err
			}
		}
		fallthrough
	case 17:
		var hasSizes bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('settings') WHERE name='page_sizes')`).Scan(&hasSizes); err != nil {
			return err
		}
		if !hasSizes {
			if _, err := tx.Exec(`ALTER TABLE settings ADD COLUMN page_sizes TEXT NOT NULL DEFAULT '{}';
 UPDATE reading SET position=position*50 WHERE book_id IN (SELECT id FROM books WHERE format='csv')`); err != nil {
				return err
			}
		}
		fallthrough
	case 18:
		var hasCodec bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('audio_tracks') WHERE name='codec')").Scan(&hasCodec); err != nil {
			return err
		}
		if !hasCodec {
			if _, err := tx.Exec("ALTER TABLE audio_tracks ADD COLUMN codec TEXT NOT NULL DEFAULT ''; ALTER TABLE audio_tracks ADD COLUMN seconds REAL NOT NULL DEFAULT 0"); err != nil {
				return err
			}
		}
		fallthrough
	case 19:
		var hasSource bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('audio_tracks') WHERE name='source')").Scan(&hasSource); err != nil {
			return err
		}
		if !hasSource {
			if _, err := tx.Exec("ALTER TABLE audio_tracks ADD COLUMN source TEXT NOT NULL DEFAULT ''; ALTER TABLE audio_tracks ADD COLUMN cue_start REAL NOT NULL DEFAULT 0"); err != nil {
				return err
			}
		}
		fallthrough
	case 20:
		if err := retireAudiobooks(tx); err != nil {
			return err
		}
		fallthrough
	case 21:
		if _, err := tx.Exec(directorySchema); err != nil {
			return err
		}
		fallthrough
	case 22:
		return upgradeProgress(tx)
	case 0:
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
		if err := writeGlobalSettings(tx, State{}); err != nil {
			return err
		}
		return upgradeProgress(tx)
	default:
		return fmt.Errorf("不支持的数据库版本 %d", version)
	}
}

func writeGlobalSettings(tx *sql.Tx, state State) error {
	ldap, err := json.Marshal(state.LDAP)
	if err != nil {
		return err
	}
	oidc, err := json.Marshal(state.OIDC)
	if err != nil {
		return err
	}
	sizes, err := json.Marshal(state.displaySettings().pageSizes)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO settings (id,password,ldap,oidc,books_per_page,page_sizes) VALUES (1,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET
 password=excluded.password,ldap=excluded.ldap,oidc=excluded.oidc,books_per_page=excluded.books_per_page,page_sizes=excluded.page_sizes`,
		state.Password, string(ldap), string(oidc), state.pageSize(), string(sizes)); err != nil {
		return err
	}
	return nil
}

func writeSettings(tx *sql.Tx, state State) error {
	if err := writeGlobalSettings(tx, state); err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE TEMP TABLE desired_users (id INTEGER PRIMARY KEY);
 CREATE TEMP TABLE desired_grants (reader_id INTEGER, library_id INTEGER, UNIQUE(reader_id,library_id));
 UPDATE libraries SET sequence=-1`); err != nil {
		return err
	}
	for i := range state.Libraries {
		lib := &state.Libraries[i]
		if lib.ID == 0 {
			lib.key = token()
			formats := strings.Join(normalizeLibraryFormats(lib.Formats), ",")
			if err := tx.QueryRow(`INSERT INTO libraries (public_key,name,directory,formats,sequence,kind) VALUES (?,?,?,?,?,?) RETURNING id`,
				lib.key, lib.Name, lib.Directory, formats, i, lib.Kind).Scan(&lib.ID); err != nil {
				return err
			}
		} else if _, err := tx.Exec(`UPDATE libraries SET name=?,directory=?,formats=?,sequence=?,kind=? WHERE id=?`, lib.Name, lib.Directory, strings.Join(normalizeLibraryFormats(lib.Formats), ","), i, lib.Kind, lib.ID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM libraries WHERE sequence=-1`); err != nil {
		return err
	}
	for key, user := range state.Users {
		id, err := ensureReader(tx, key)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO users(id,username,source,password_hash,disabled,role) VALUES (?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET username=excluded.username,
 source=excluded.source,password_hash=excluded.password_hash,disabled=excluded.disabled,role=excluded.role`, id, user.Username, user.Source, user.PasswordHash, user.Disabled, user.Role); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO desired_users VALUES (?)`, id); err != nil {
			return err
		}
		for _, lib := range user.LibraryIDs {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO desired_grants (reader_id,library_id) SELECT ?,id FROM libraries WHERE id=?`, id, lib); err != nil {
				return err
			}
		}
	}
	_, err := tx.Exec(`DELETE FROM users WHERE id NOT IN (SELECT id FROM desired_users);
 DELETE FROM grants WHERE (reader_id,library_id) NOT IN (SELECT reader_id,library_id FROM desired_grants);
 INSERT OR IGNORE INTO grants (reader_id,library_id) SELECT reader_id,library_id FROM desired_grants;
 DROP TABLE desired_grants; DROP TABLE desired_users`)
	return err
}

func ensureReader(tx *sql.Tx, key string) (int64, error) {
	if _, err := tx.Exec(`INSERT INTO readers (public_key) VALUES (?) ON CONFLICT(public_key) DO NOTHING`, key); err != nil {
		return 0, err
	}
	var id int64
	err := tx.QueryRow(`SELECT id FROM readers WHERE public_key=?`, key).Scan(&id)
	return id, err
}

func readRows(db *sql.DB, query string, read func(*sql.Rows) error, args ...any) error {
	return readRowsContext(context.Background(), db, query, read, args...)
}

func readRowsContext(ctx context.Context, db *sql.DB, query string, read func(*sql.Rows) error, args ...any) error {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := read(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func loadSettings(db *sql.DB) (State, error) {
	state := State{Users: map[string]User{}}
	var ldap, oidc, sizes string
	if err := db.QueryRow(`SELECT password,ldap,oidc,books_per_page,page_sizes FROM settings WHERE id=1`).Scan(&state.Password, &ldap, &oidc, &state.BooksPerPage, &sizes); err != nil {
		return state, err
	}
	state.PageSizes = defaultDisplaySettings().pageSizes
	if err := json.Unmarshal([]byte(sizes), &state.PageSizes); err != nil {
		return state, err
	}
	if !state.displaySettings().valid() {
		return state, fmt.Errorf("系统参数中的显示数量超出范围")
	}
	config, err := loadLDAPConfig([]byte(ldap))
	if err != nil {
		return state, err
	}
	state.LDAP = config
	if err := json.Unmarshal([]byte(oidc), &state.OIDC); err != nil {
		return state, err
	}
	if err := readRows(db, `SELECT id,name,directory,formats,public_key,kind FROM libraries ORDER BY sequence`, func(rows *sql.Rows) error {
		var lib Library
		var formats string
		if err := rows.Scan(&lib.ID, &lib.Name, &lib.Directory, &formats, &lib.key, &lib.Kind); err != nil {
			return err
		}
		lib.Formats = normalizeLibraryFormats(strings.Split(formats, ","))
		if formats, ok := libraryFormats[lib.Kind]; ok {
			lib.Formats = filterLibraryFormats(formats)
		}
		state.Libraries = append(state.Libraries, lib)
		return nil
	}); err != nil {
		return state, err
	}
	if err := readRows(db, `SELECT r.public_key,u.username,u.source,u.password_hash,u.disabled,u.role FROM users u JOIN readers r ON r.id=u.id`, func(rows *sql.Rows) error {
		var id string
		var user User
		if err := rows.Scan(&id, &user.Username, &user.Source, &user.PasswordHash, &user.Disabled, &user.Role); err != nil {
			return err
		}
		state.Users[id] = user
		return nil
	}); err != nil {
		return state, err
	}
	err = readRows(db, `SELECT r.public_key,g.library_id FROM grants g JOIN readers r ON r.id=g.reader_id ORDER BY g.library_id`, func(rows *sql.Rows) error {
		var id string
		var library int64
		if err := rows.Scan(&id, &library); err != nil {
			return err
		}
		user := state.Users[id]
		user.LibraryIDs = append(user.LibraryIDs, library)
		state.Users[id] = user
		return nil
	})
	return state, err
}

func fromMillis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }
