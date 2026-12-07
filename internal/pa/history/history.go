// Package history persists metadata for local Personal Agent runs. It accepts
// only fixed event kinds and integers, not transcripts, paths or tool input.
package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "github.com/ncruces/go-sqlite3/driver"
)

const (
	databaseName  = "pa-history.sqlite3"
	schemaVersion = 1
	MaxEvents     = 10000
	MaxPage       = 100
)

var (
	ErrInvalid  = errors.New("invalid history request")
	ErrConflict = errors.New("history event does not extend an incomplete run")
	ErrNotFound = errors.New("run not found in session")
	ErrCorrupt  = errors.New("invalid history database; inspect offline")
)

type Kind string

const (
	Started   Kind = "run.started"
	Delta     Kind = "run.delta"
	Completed Kind = "run.completed"
	Canceled  Kind = "run.canceled"
	Failed    Kind = "run.failed"
)

type State string

const (
	Incomplete State = "incomplete"
	Done       State = "completed"
	Stopped    State = "canceled"
	Error      State = "failed"
)

type Summary struct {
	Session uint64 `json:"session_id"`
	Run     uint64 `json:"run_id"`
	State   State  `json:"state"`
	Last    uint64 `json:"last_sequence"`
}

type Event struct {
	Sequence uint64 `json:"sequence"`
	Kind     Kind   `json:"kind"`
}

type RunPage struct {
	Runs []Summary `json:"runs"`
	Next uint64    `json:"next_cursor"`
	More bool      `json:"more"`
}

type EventPage struct {
	Run Summary `json:"run"`
	Events []Event `json:"events"`
	Next uint64 `json:"next_cursor"`
	More bool `json:"more"`
}

type Store struct{ db *sql.DB }

func (s *Store) Close() error { return s.db.Close() }

const createRuns = `CREATE TABLE runs (
	run_id INTEGER PRIMARY KEY CHECK (run_id > 0),
	session_id INTEGER NOT NULL CHECK (session_id > 0)
) STRICT`
const createIndex = `CREATE INDEX runs_in_session ON runs(session_id, run_id)`
const createEvents = `CREATE TABLE events (
	run_id INTEGER NOT NULL REFERENCES runs(run_id),
	sequence INTEGER NOT NULL CHECK (sequence BETWEEN 1 AND 10000),
	kind TEXT NOT NULL CHECK (kind IN ('run.started','run.delta','run.completed','run.canceled','run.failed')),
	PRIMARY KEY (run_id, sequence)
) STRICT`

// Open only creates a database if create is explicit and the filename is
// absent. dir is a trusted, dedicated private local directory, not model input.
func Open(ctx context.Context, dir string, create bool) (*Store, error) {
	if !filepath.IsAbs(dir) {
		return nil, ErrInvalid
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	path := filepath.ToSlash(filepath.Join(dir, databaseName))
	if strings.HasPrefix(path, "//") {
		return nil, ErrInvalid
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, name := range []string{databaseName, databaseName + "-journal", databaseName + "-wal", databaseName + "-shm"} {
		fi, err := root.Lstat(name)
		switch {
		case err == nil && (!fi.Mode().IsRegular() || create):
			return nil, ErrInvalid
		case err == nil:
		case errors.Is(err, fs.ErrNotExist) && (create || name != databaseName):
		default:
			return nil, err
		}
	}
	if create {
		f, err := root.OpenFile(databaseName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	}
	params := url.Values{
		"mode": {"rw"},
		"_txlock": {"immediate"},
		"_pragma": {"busy_timeout(3000)", "foreign_keys(ON)", "synchronous(FULL)", "trusted_schema(OFF)"},
	}
	dsn := url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: params.Encode()}
	db, err := sql.Open("sqlite3", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.prepare(ctx, create); err != nil {
		return nil, errors.Join(ErrCorrupt, err, s.Close())
	}
	return s, nil
}

func (s *Store) prepare(ctx context.Context, create bool) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: !create})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if create {
		for _, statement := range []string{createRuns, createIndex, createEvents, `PRAGMA user_version = 1`} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
	}
	var version int
	if err := tx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version != schemaVersion {
		return fmt.Errorf("unsupported history schema %d", version)
	}
	schema := map[string]string{"runs": createRuns, "runs_in_session": createIndex, "events": createEvents}
	rows, err := tx.QueryContext(ctx, `SELECT name, sql FROM sqlite_schema WHERE name NOT GLOB 'sqlite_autoindex_*'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var name, stmt string
		if err := rows.Scan(&name, &stmt); err != nil {
			rows.Close()
			return err
		}
		if schema[name] != stmt || stmt == "" {
			rows.Close()
			return ErrCorrupt
		}
		delete(schema, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(schema) != 0 {
		return errors.Join(ErrCorrupt, err)
	}
	var check string
	if err := tx.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&check); err != nil || check != "ok" {
		return errors.Join(ErrCorrupt, err)
	}
	rows, err = tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	orphan := rows.Next()
	rows.Close()
	if err := rows.Err(); err != nil || orphan {
		return errors.Join(ErrCorrupt, err)
	}
	return tx.Commit()
}

func validID(id uint64) bool { return id != 0 && id <= math.MaxInt64 }

func pageOK(after uint64, limit int) bool {
	return after <= math.MaxInt64 && limit > 0 && limit <= MaxPage
}

func advance(state State, seq uint64, kind Kind) (State, bool) {
	if seq == 1 && state == "" && kind == Started {
		return Incomplete, true
	}
	if seq <= 1 || state != Incomplete {
		return "", false
	}
	switch kind {
	case Delta:
		return Incomplete, true
	case Completed:
		return Done, true
	case Canceled:
		return Stopped, true
	case Failed:
		return Error, true
	default:
		return "", false
	}
}

// Begin assigns a DB-owned run ID and commits its first event atomically.
func (s *Store) Begin(ctx context.Context, session uint64) (Summary, error) {
	if !validID(session) {
		return Summary{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Summary{}, err
	}
	defer tx.Rollback()
	row, err := tx.ExecContext(ctx, `INSERT INTO runs(session_id) VALUES (?)`, session)
	if err != nil {
		return Summary{}, err
	}
	id, err := row.LastInsertId()
	if err != nil {
		return Summary{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO events VALUES (?, 1, ?)`, id, Started); err != nil {
		return Summary{}, err
	}
	if err := tx.Commit(); err != nil {
		return Summary{}, err
	}
	return Summary{session, uint64(id), Incomplete, 1}, nil
}

// Append stores metadata only. Expected sequence and transition are validated
// in the same transaction as the append, so competing writers cannot both
// commit at the same cursor. "Incomplete" is not a claim that work is running.
func (s *Store) Append(ctx context.Context, session, run, sequence uint64, kind Kind) (Summary, error) {
	if !validID(session) || !validID(run) || sequence < 2 || sequence > MaxEvents {
		return Summary{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Summary{}, err
	}
	defer tx.Rollback()
	current, err := inspect(ctx, tx, session, run, nil)
	if err != nil {
		return Summary{}, err
	}
	next, ok := advance(current.State, sequence, kind)
	if !ok || sequence != current.Last+1 {
		return Summary{}, ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO events VALUES (?, ?, ?)`, run, sequence, kind); err != nil {
		return Summary{}, err
	}
	if err := tx.Commit(); err != nil {
		return Summary{}, err
	}
	return Summary{session, run, next, sequence}, nil
}

func inspect(ctx context.Context, tx *sql.Tx, session, run uint64, visit func(Event)) (Summary, error) {
	rows, err := tx.QueryContext(ctx, `SELECT sequence, kind FROM runs
		LEFT JOIN events USING (run_id) WHERE session_id = ? AND run_id = ? ORDER BY sequence`, session, run)
	if err != nil {
		return Summary{}, err
	}
	defer rows.Close()
	summary := Summary{Session: session, Run: run}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Sequence, &e.Kind); err != nil {
			return Summary{}, errors.Join(ErrCorrupt, err)
		}
		next, ok := advance(summary.State, e.Sequence, e.Kind)
		if !ok || e.Sequence != summary.Last+1 || e.Sequence > MaxEvents {
			return Summary{}, ErrCorrupt
		}
		summary.State, summary.Last = next, e.Sequence
		if visit != nil {
			visit(e)
		}
	}
	if err := rows.Err(); err != nil {
		return Summary{}, err
	}
	if summary.Last == 0 {
		return Summary{}, ErrNotFound
	}
	return summary, nil
}

func (s *Store) Status(ctx context.Context, session, run uint64) (Summary, error) {
	if !validID(session) || !validID(run) {
		return Summary{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Summary{}, err
	}
	defer tx.Rollback()
	return inspect(ctx, tx, session, run, nil)
}

func (s *Store) List(ctx context.Context, session, after uint64, limit int) (RunPage, error) {
	if !validID(session) || !pageOK(after, limit) {
		return RunPage{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return RunPage{}, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT run_id FROM runs
		WHERE session_id = ? AND run_id > ? ORDER BY run_id LIMIT ?`, session, after, limit+1)
	if err != nil {
		return RunPage{}, err
	}
	ids := make([]uint64, 0, limit+1)
	for rows.Next() {
		var id uint64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return RunPage{}, errors.Join(ErrCorrupt, err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return RunPage{}, err
	}
	out := RunPage{Runs: make([]Summary, 0, limit), Next: after, More: len(ids) > limit}
	for _, id := range ids[:min(limit, len(ids))] {
		summary, err := inspect(ctx, tx, session, id, nil)
		if err != nil {
			return RunPage{}, err
		}
		out.Runs = append(out.Runs, summary)
		out.Next = id
	}
	return out, nil
}

func (s *Store) Read(ctx context.Context, session, run, after uint64, limit int) (EventPage, error) {
	if !validID(session) || !validID(run) || !pageOK(after, limit) || after > MaxEvents {
		return EventPage{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return EventPage{}, err
	}
	defer tx.Rollback()
	out := EventPage{Events: make([]Event, 0, limit), Next: after}
	out.Run, err = inspect(ctx, tx, session, run, func(e Event) {
		if e.Sequence <= after {
			return
		}
		if len(out.Events) == limit {
			out.More = true
			return
		}
		out.Events = append(out.Events, e)
		out.Next = e.Sequence
	})
	if err != nil {
		return EventPage{}, err
	}
	if after > out.Run.Last {
		return EventPage{}, ErrInvalid
	}
	return out, nil
}
