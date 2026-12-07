package sessionstore

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ncruces/go-sqlite3"
	_ "github.com/ncruces/go-sqlite3/driver"
)

const databaseName = "pa-conversations.sqlite3"

const createSessions = `CREATE TABLE sessions (
	session_id INTEGER PRIMARY KEY CHECK (session_id > 0),
	revision INTEGER NOT NULL CHECK (revision BETWEEN 0 AND 4096)
) STRICT`

const createTurns = `CREATE TABLE turns (
	session_id INTEGER NOT NULL REFERENCES sessions(session_id),
	revision INTEGER NOT NULL CHECK (revision BETWEEN 1 AND 4096),
	operation_id TEXT NOT NULL CHECK (length(operation_id) = 26 AND operation_id NOT GLOB '*[^A-Z2-7]*'),
	user_text TEXT NOT NULL CHECK (length(CAST(user_text AS BLOB)) BETWEEN 1 AND 32768 AND instr(user_text, char(0)) = 0),
	assistant_text TEXT NOT NULL CHECK (length(CAST(assistant_text AS BLOB)) BETWEEN 1 AND 32768 AND instr(assistant_text, char(0)) = 0),
	review_receipt TEXT NOT NULL CHECK (review_receipt = '' OR (length(review_receipt) = 64 AND review_receipt NOT GLOB '*[^a-f0-9]*')),
	PRIMARY KEY (session_id, revision),
	UNIQUE (session_id, operation_id)
) STRICT`

type Store struct{ db *sql.DB }

func storeError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return ErrUnavailable
}

func (s *Store) Close() error {
	if err := s.db.Close(); err != nil {
		return ErrUnavailable
	}
	return nil
}

func private(fi fs.FileInfo) bool {
	// Go permissions are not an ACL verifier on Windows; the trusted host
	// must choose a user-private directory there.
	return runtime.GOOS == "windows" || fi.Mode().Perm()&0077 == 0
}

// Open requires a trusted, host-selected private local directory. Explicit
// create claims only a new file. An ordinary open never imports or re-creates
// a database. Raw driver/path diagnostics are not surfaced to consumers.
func Open(ctx context.Context, dir string, create bool) (*Store, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(dir) {
		return nil, ErrInvalid
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, storeError(ctx)
	}
	path := filepath.ToSlash(filepath.Join(dir, databaseName))
	if strings.HasPrefix(path, "//") {
		return nil, ErrInvalid
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, storeError(ctx)
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return nil, storeError(ctx)
	}
	if !private(info) {
		return nil, ErrInvalid
	}
	for _, name := range []string{databaseName, databaseName + "-journal", databaseName + "-wal", databaseName + "-shm"} {
		fi, err := root.Lstat(name)
		switch {
		case err == nil && create:
			return nil, ErrConflict
		case err == nil && (!fi.Mode().IsRegular() || !private(fi)):
			return nil, ErrInvalid
		case err == nil:
		case errors.Is(err, fs.ErrNotExist) && (create || name != databaseName):
		case errors.Is(err, fs.ErrNotExist):
			return nil, ErrNotFound
		default:
			return nil, storeError(ctx)
		}
	}
	if create {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, err := root.OpenFile(databaseName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, fs.ErrExist) {
			return nil, ErrConflict
		}
		if err != nil {
			return nil, storeError(ctx)
		}
		if err := f.Close(); err != nil {
			return nil, storeError(ctx)
		}
	}
	params := url.Values{
		"mode":    {"rw"},
		"_txlock": {"immediate"},
		"_pragma": {"busy_timeout(3000)", "foreign_keys(ON)", "synchronous(FULL)", "trusted_schema(OFF)"},
	}
	// Do not prepend a slash to a Windows volume-qualified path.
	dsn := url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: params.Encode()}
	db, err := sql.Open("sqlite3", dsn.String())
	if err != nil {
		return nil, storeError(ctx)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.prepare(ctx, create); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) prepare(ctx context.Context, create bool) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: !create})
	if err != nil {
		return schemaError(ctx, err)
	}
	defer tx.Rollback()
	if create {
		for _, statement := range []string{createSessions, createTurns, `PRAGMA user_version = 1`} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return schemaError(ctx, err)
			}
		}
	}
	var version int
	if err := tx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != 1 {
		return schemaError(ctx, err)
	}
	schema := map[string]string{"sessions": createSessions, "turns": createTurns}
	rows, err := tx.QueryContext(ctx, `SELECT type, name, sql FROM sqlite_schema WHERE name NOT GLOB 'sqlite_autoindex_*'`)
	if err != nil {
		return schemaError(ctx, err)
	}
	for rows.Next() {
		var typ, name, stmt string
		if err := rows.Scan(&typ, &name, &stmt); err != nil || typ != "table" || stmt == "" || schema[name] != stmt {
			rows.Close()
			return schemaError(ctx, err)
		}
		delete(schema, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(schema) != 0 {
		return schemaError(ctx, err)
	}
	var check string
	if err := tx.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&check); err != nil || check != "ok" {
		return schemaError(ctx, err)
	}
	rows, err = tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return schemaError(ctx, err)
	}
	orphan := rows.Next()
	rows.Close()
	if err := rows.Err(); err != nil || orphan {
		return schemaError(ctx, err)
	}
	if err := tx.Commit(); err != nil {
		if create {
			return ErrCommitUnknown
		}
		return storeError(ctx)
	}
	return nil
}

func schemaError(ctx context.Context, cause error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, unavailable := range []sqlite3.ErrorCode{
		sqlite3.BUSY, sqlite3.LOCKED, sqlite3.IOERR, sqlite3.CANTOPEN, sqlite3.READONLY, sqlite3.PERM, sqlite3.FULL,
	} {
		if errors.Is(cause, unavailable) {
			return ErrUnavailable
		}
	}
	return ErrCorrupt
}
