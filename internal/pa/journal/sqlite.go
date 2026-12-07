package journal

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "github.com/ncruces/go-sqlite3/driver"
)

const (
	sqliteFile    = "pa-state.sqlite3"
	schemaVersion = 1

	createMetadata = `CREATE TABLE metadata (
		singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
		identity TEXT NOT NULL
	) STRICT`
	createRuns = `CREATE TABLE runs (
		id TEXT PRIMARY KEY CHECK (length(id) = 64 AND id NOT GLOB '*[^0-9a-f]*'),
		binding TEXT NOT NULL CHECK (length(binding) = 64 AND binding NOT GLOB '*[^0-9a-f]*')
	) STRICT`
	createEvents = `CREATE TABLE events (
		run_id TEXT NOT NULL REFERENCES runs(id),
		ordinal INTEGER NOT NULL,
		state TEXT NOT NULL,
		PRIMARY KEY (run_id, ordinal),
		CHECK ((ordinal = 1 AND state IN ('approved', 'rejected')) OR
		       (ordinal = 2 AND state = 'uncertain') OR
		       (ordinal = 3 AND state IN ('applied', 'stale')))
	) STRICT`
)

// SQLiteLog is an alternate journal for a host's dedicated private directory.
// The run key is a stable frame identity. Events are immutable audit entries,
// not a saved model transcript or instructions to run a tool again.
type SQLiteLog struct{ db *sql.DB }

// OpenSQLite never implicitly initializes or migrates an existing database.
// initialize requires an absent database; otherwise the trusted caller must
// identify the same state/fixture pair used when the database was created.
func OpenSQLite(dir, identity string, initialize bool) (*SQLiteLog, error) {
	if identity == "" || len(identity) > 128 {
		return nil, ErrConflict
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(absolute)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	// See README: the state directory itself is host-owned trusted local
	// storage. Reject existing links/non-regular DB and SQLite sidecar files.
	for _, name := range []string{sqliteFile, sqliteFile + "-journal", sqliteFile + "-wal", sqliteFile + "-shm"} {
		info, err := root.Lstat(name)
		switch {
		case err == nil && (!info.Mode().IsRegular() || initialize):
			return nil, fmt.Errorf("%w: unexpected database file", ErrCorrupt)
		case err == nil:
		case errors.Is(err, fs.ErrNotExist) && (initialize || name != sqliteFile):
		default:
			return nil, err
		}
	}
	if initialize {
		file, err := root.OpenFile(sqliteFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		if err := file.Close(); err != nil {
			return nil, err
		}
	}
	path := filepath.ToSlash(filepath.Join(absolute, sqliteFile))
	if strings.HasPrefix(path, "//") {
		return nil, fmt.Errorf("%w: use a local state directory", ErrConflict)
	}
	params := url.Values{
		"mode": {"rw"},
		"_txlock": {"immediate"},
		"_pragma": {"busy_timeout(3000)", "foreign_keys(ON)", "synchronous(FULL)", "trusted_schema(OFF)"},
	}
	// Keep the drive letter in file:C:/... on Windows. A URI with
	// file:///C:/... reaches the Go VFS as /C:/..., which is not a Windows path.
	u := url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: params.Encode()}
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	l := &SQLiteLog{db: db}
	if err := l.configure(identity, initialize); err != nil {
		return nil, errors.Join(fmt.Errorf("%w: %w", ErrCorrupt, err), db.Close())
	}
	return l, nil
}

func (l *SQLiteLog) Close() error { return l.db.Close() }

func (l *SQLiteLog) configure(identity string, initialize bool) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	schema := map[string]string{"metadata": createMetadata, "runs": createRuns, "events": createEvents}
	if initialize {
		for _, stmt := range []string{createMetadata, createRuns, createEvents, `PRAGMA user_version = 1`} {
			if _, err := tx.Exec(stmt); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`INSERT INTO metadata VALUES (1, ?)`, identity); err != nil {
			return err
		}
	}
	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version != schemaVersion {
		return fmt.Errorf("unsupported SQLite journal schema %d", version)
	}
	rows, err := tx.Query(`SELECT type, name, sql FROM sqlite_schema WHERE name NOT GLOB 'sqlite_autoindex_*'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var typ, name, stmt string
		if err := rows.Scan(&typ, &name, &stmt); err != nil {
			rows.Close()
			return err
		}
		if typ != "table" || schema[name] != stmt {
			rows.Close()
			return errors.New("unexpected SQLite journal schema object")
		}
		delete(schema, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(schema) != 0 {
		return errors.New("missing SQLite journal schema object")
	}
	var recorded, check string
	if err := tx.QueryRow(`SELECT identity FROM metadata WHERE singleton = 1`).Scan(&recorded); err != nil {
		return err
	}
	if identity != recorded {
		return errors.New("SQLite journal belongs to a different workspace")
	}
	if err := tx.QueryRow(`PRAGMA quick_check(1)`).Scan(&check); err != nil {
		return err
	}
	if check != "ok" {
		return errors.New("SQLite integrity check failed")
	}
	rows, err = tx.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	found := rows.Next()
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if found {
		return errors.New("SQLite journal contains orphaned events")
	}
	return tx.Commit()
}

type querier interface {
	Query(string, ...any) (*sql.Rows, error)
}

func sqliteState(q querier, id, bind string) (State, error) {
	rows, err := q.Query(`SELECT binding, ordinal, state FROM runs
		LEFT JOIN events ON id = run_id WHERE id = ? ORDER BY ordinal`, id)
	if err != nil {
		return Uncertain, err
	}
	defer rows.Close()
	current := Pending
	for n := 1; rows.Next(); n++ {
		var recorded string
		var ordinal sql.NullInt64
		var event sql.NullString
		if err := rows.Scan(&recorded, &ordinal, &event); err != nil {
			return Uncertain, err
		}
		if !valid(recorded) || !ordinal.Valid || int64(n) != ordinal.Int64 || !event.Valid {
			return Uncertain, ErrCorrupt
		}
		if bind != "" && bind != recorded {
			return Uncertain, ErrConflict
		}
		next := State(event.String)
		switch {
		case current == Pending && (next == Approved || next == Rejected),
			current == Approved && next == Uncertain,
			current == Uncertain && (next == Applied || next == Stale):
			current = next
		default:
			return Uncertain, ErrCorrupt
		}
	}
	if err := rows.Err(); err != nil {
		return Uncertain, err
	}
	return current, nil
}

func (l *SQLiteLog) Status(id, bind string) (State, error) {
	if !valid(id) || !valid(bind) {
		return Uncertain, ErrConflict
	}
	return sqliteState(l.db, id, bind)
}

func (l *SQLiteLog) Inspect(id string) (State, error) {
	if !valid(id) {
		return Uncertain, ErrConflict
	}
	return sqliteState(l.db, id, "")
}

func (l *SQLiteLog) transition(id, bind string, from, to State, ordinal int) error {
	if !valid(id) || !valid(bind) {
		return ErrConflict
	}
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := sqliteState(tx, id, bind)
	if err != nil {
		return err
	}
	if current != from {
		return fmt.Errorf("%w: state is %s", ErrConflict, current)
	}
	if from == Pending {
		if _, err := tx.Exec(`INSERT INTO runs VALUES (?, ?)`, id, bind); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO events VALUES (?, ?, ?)`, id, ordinal, string(to)); err != nil {
		return err
	}
	return tx.Commit()
}

func (l *SQLiteLog) Decide(id, bind string, approve bool) error {
	d := Rejected
	if approve {
		d = Approved
	}
	return l.transition(id, bind, Pending, d, 1)
}

func (l *SQLiteLog) Begin(id, bind string) error {
	return l.transition(id, bind, Approved, Uncertain, 2)
}

// Finish is only called by the successful claimant of Begin. Uncertain
// operations left by an interrupted claimant are inspected, never replayed.
func (l *SQLiteLog) Finish(id, bind string, outcome State) error {
	if outcome != Applied && outcome != Stale {
		return ErrConflict
	}
	return l.transition(id, bind, Uncertain, outcome, 3)
}
