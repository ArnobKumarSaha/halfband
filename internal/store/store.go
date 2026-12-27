package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrDuplicate = errors.New("already exists")
)

const (
	dateLayout  = "2006-01-02"
	keepBackups = 14
)

type Store struct {
	db   *sql.DB
	path string
}

var migrations = []string{`
CREATE TABLE users (
	id INTEGER PRIMARY KEY,
	username TEXT NOT NULL COLLATE NOCASE UNIQUE,
	password_hash TEXT NOT NULL,
	recovery_hash TEXT NOT NULL,
	timezone TEXT NOT NULL DEFAULT 'UTC',
	exam_date TEXT NOT NULL DEFAULT '',
	new_per_day INTEGER NOT NULL DEFAULT 10,
	target_listening REAL NOT NULL DEFAULT 7,
	target_reading REAL NOT NULL DEFAULT 7,
	target_writing REAL NOT NULL DEFAULT 7,
	target_speaking REAL NOT NULL DEFAULT 7,
	created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE sessions (
	token_hash TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at INTEGER NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_id);
CREATE TABLE attempts (
	id INTEGER PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	module TEXT NOT NULL CHECK (module IN ('listening','reading','writing','speaking')),
	source TEXT NOT NULL,
	test TEXT NOT NULL DEFAULT '',
	part TEXT NOT NULL DEFAULT '',
	taken_on TEXT NOT NULL,
	correct INTEGER NOT NULL DEFAULT 0,
	total INTEGER NOT NULL DEFAULT 0,
	minutes INTEGER NOT NULL DEFAULT 0,
	band REAL NOT NULL DEFAULT 0,
	c1 REAL NOT NULL DEFAULT 0,
	c2 REAL NOT NULL DEFAULT 0,
	c3 REAL NOT NULL DEFAULT 0,
	c4 REAL NOT NULL DEFAULT 0,
	notes TEXT NOT NULL DEFAULT ''
);
CREATE INDEX attempts_user ON attempts(user_id, module, taken_on);
CREATE TABLE attempt_wrong (
	attempt_id INTEGER NOT NULL REFERENCES attempts(id) ON DELETE CASCADE,
	question_no INTEGER NOT NULL,
	question_type TEXT NOT NULL,
	PRIMARY KEY (attempt_id, question_no)
);
CREATE TABLE rules (
	id INTEGER PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	kind TEXT NOT NULL CHECK (kind IN ('official','tip','mine')),
	module TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL,
	body TEXT NOT NULL DEFAULT '',
	source_url TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX rules_title ON rules(user_id, module, title COLLATE NOCASE);
CREATE TABLE errors (
	id INTEGER PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	module TEXT NOT NULL CHECK (module IN ('listening','reading','writing','speaking')),
	mine TEXT NOT NULL,
	correct TEXT NOT NULL,
	type TEXT NOT NULL DEFAULT '',
	why TEXT NOT NULL DEFAULT '',
	lesson TEXT NOT NULL DEFAULT '',
	source TEXT NOT NULL DEFAULT '',
	repeats INTEGER NOT NULL DEFAULT 1,
	last_seen TEXT NOT NULL,
	attempt_id INTEGER REFERENCES attempts(id) ON DELETE SET NULL,
	rule_id INTEGER REFERENCES rules(id) ON DELETE SET NULL
);
CREATE INDEX errors_user ON errors(user_id, module);
CREATE INDEX errors_attempt ON errors(attempt_id);
CREATE INDEX errors_rule ON errors(rule_id);
CREATE TABLE items (
	id INTEGER PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	kind TEXT NOT NULL CHECK (kind IN ('vocab','phrase','structure')),
	text TEXT NOT NULL,
	meaning TEXT NOT NULL DEFAULT '',
	example TEXT NOT NULL DEFAULT '',
	synonyms TEXT NOT NULL DEFAULT '',
	antonyms TEXT NOT NULL DEFAULT '',
	collocations TEXT NOT NULL DEFAULT '',
	note TEXT NOT NULL DEFAULT '',
	topic TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX items_text ON items(user_id, kind, text COLLATE NOCASE);
CREATE TABLE cards (
	id INTEGER PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	target_type TEXT NOT NULL CHECK (target_type IN ('item','error','rule')),
	target_id INTEGER NOT NULL,
	step INTEGER NOT NULL DEFAULT 0,
	due_on TEXT NOT NULL DEFAULT '',
	introduced_on TEXT NOT NULL DEFAULT '',
	reviewed_at INTEGER NOT NULL DEFAULT 0,
	paused INTEGER NOT NULL DEFAULT 0,
	UNIQUE (target_type, target_id)
);
CREATE INDEX cards_due ON cards(user_id, paused, due_on);
CREATE TRIGGER items_card_delete AFTER DELETE ON items BEGIN
	DELETE FROM cards WHERE target_type = 'item' AND target_id = OLD.id;
END;
CREATE TRIGGER errors_card_delete AFTER DELETE ON errors BEGIN
	DELETE FROM cards WHERE target_type = 'error' AND target_id = OLD.id;
END;
CREATE TRIGGER rules_card_delete AFTER DELETE ON rules BEGIN
	DELETE FROM cards WHERE target_type = 'rule' AND target_id = OLD.id;
END;
`}

func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	dsn := (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath()}).String() +
		"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	s := &Store{db: db, path: path}
	if err := s.migrate(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, errors.Join(fmt.Errorf("restrict database file: %w", err), db.Close())
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func (s *Store) migrate(ctx context.Context) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var version int
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return fmt.Errorf("read schema version: %w", err)
		}
		if version > len(migrations) {
			return fmt.Errorf("database schema %d is newer than this program supports (%d)", version, len(migrations))
		}
		for i := version; i < len(migrations); i++ {
			if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
				return fmt.Errorf("apply migration %d: %w", i+1, err)
			}
		}
		_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", len(migrations)))
		return err
	})
}

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	if err := fn(tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			return errors.Join(err, rbErr)
		}
		return err
	}
	return tx.Commit()
}

func (s *Store) Backup(ctx context.Context) error {
	dir := filepath.Join(filepath.Dir(s.path), "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	target := filepath.Join(dir, "halfband-"+time.Now().UTC().Format("20060102-150405")+".db")
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", target); err != nil {
		return fmt.Errorf("write backup: %w", err)
	}
	if err := os.Chmod(target, 0o600); err != nil {
		return fmt.Errorf("restrict backup file: %w", err)
	}
	old, err := filepath.Glob(filepath.Join(dir, "halfband-*.db"))
	if err != nil {
		return err
	}
	sort.Strings(old)
	for len(old) > keepBackups {
		if err := os.Remove(old[0]); err != nil {
			return fmt.Errorf("remove old backup: %w", err)
		}
		old = old[1:]
	}
	return nil
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return wrapUnique(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func wrapUnique(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrDuplicate
	}
	return err
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func collect[T any](rows *sql.Rows, err error, scan func(*sql.Rows) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func likePattern(q string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q) + "%"
}
