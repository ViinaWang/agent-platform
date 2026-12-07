package sessionstore

import (
	"context"
	"database/sql"
	"errors"
)

const fields = `revision, operation_id, user_text, assistant_text, review_receipt`

type scanner interface{ Scan(...any) error }

func scanTurn(row scanner, id SessionID) (Turn, error) {
	out := Turn{SessionID: id}
	err := row.Scan(&out.Revision, &out.OperationID, &out.UserText, &out.AssistantText, &out.ReviewReceiptRef)
	return out, err
}

func readSession(ctx context.Context, tx *sql.Tx, id int64) (Session, error) {
	var rev Revision
	var count, maximum uint64
	err := tx.QueryRowContext(ctx, `SELECT revision,
		(SELECT count(*) FROM turns WHERE session_id = s.session_id),
		COALESCE((SELECT max(revision) FROM turns WHERE session_id = s.session_id), 0)
		FROM sessions AS s WHERE session_id = ?`, id).Scan(&rev, &count, &maximum)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, storeError(ctx)
	}
	if rev > MaxTurns || count != uint64(rev) || maximum != uint64(rev) {
		return Session{}, ErrCorrupt
	}
	return Session{ID: sessionID(id), Revision: rev}, nil
}

func (s *Store) Create(ctx context.Context) (Session, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, storeError(ctx)
	}
	defer tx.Rollback()
	row, err := tx.ExecContext(ctx, `INSERT INTO sessions(revision) VALUES (0)`)
	if err != nil {
		return Session{}, storeError(ctx)
	}
	id, err := row.LastInsertId()
	if err != nil || id <= 0 {
		return Session{}, ErrCorrupt
	}
	if err := tx.Commit(); err != nil {
		return Session{}, ErrCommitUnknown
	}
	return Session{ID: sessionID(id)}, nil
}

func lookup(ctx context.Context, tx *sql.Tx, n int64, session Session, op OperationID) (Turn, error) {
	row := tx.QueryRowContext(ctx, `SELECT `+fields+` FROM turns WHERE session_id = ? AND operation_id = ?`, n, op)
	turn, err := scanTurn(row, session.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return Turn{}, ErrNotFound
	}
	if err != nil {
		return Turn{}, storeError(ctx)
	}
	if turn.Revision == 0 || turn.Revision > session.Revision || !validInput(turn.input()) {
		return Turn{}, ErrCorrupt
	}
	return turn, nil
}

// Append only commits an already completed pair. Exact retries of that pair
// are idempotent within the session, even when expected is now stale. A new
// operation ID needs the exact current revision; a reused ID cannot be given
// different content. If a commit is uncertain, inspect LookupOperation rather
// than asking a model or tool to repeat the work.
func (s *Store) Append(ctx context.Context, id SessionID, expected Revision, in TurnInput) (Turn, error) {
	n, ok := parseID(id)
	if !ok || expected > MaxTurns || !validInput(in) {
		return Turn{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Turn{}, storeError(ctx)
	}
	defer tx.Rollback()
	current, err := readSession(ctx, tx, n)
	if err != nil {
		return Turn{}, err
	}
	existing, err := lookup(ctx, tx, n, current, in.OperationID)
	if err == nil {
		if existing.input() == in {
			return existing, nil
		}
		return Turn{}, ErrConflict
	}
	if !errors.Is(err, ErrNotFound) {
		return Turn{}, err
	}
	if current.Revision != expected {
		return Turn{}, ErrConflict
	}
	if expected == MaxTurns {
		return Turn{}, ErrLimit
	}
	next := expected + 1
	if _, err := tx.ExecContext(ctx, `INSERT INTO turns VALUES (?, ?, ?, ?, ?, ?)`,
		n, next, in.OperationID, in.UserText, in.AssistantText, in.ReviewReceiptRef); err != nil {
		return Turn{}, storeError(ctx)
	}
	result, err := tx.ExecContext(ctx, `UPDATE sessions SET revision = ? WHERE session_id = ? AND revision = ?`, next, n, expected)
	if err != nil {
		return Turn{}, storeError(ctx)
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return Turn{}, ErrCorrupt
	}
	if err := tx.Commit(); err != nil {
		return Turn{}, ErrCommitUnknown
	}
	return Turn{SessionID: id, Revision: next, OperationID: in.OperationID, UserText: in.UserText,
		AssistantText: in.AssistantText, ReviewReceiptRef: in.ReviewReceiptRef}, nil
}

// LookupOperation is a read-only reconciliation; an absent turn does not
// assert that a prior external model or tool operation did not happen.
func (s *Store) LookupOperation(ctx context.Context, id SessionID, op OperationID) (Turn, error) {
	n, ok := parseID(id)
	if !ok || !validOperation(op) {
		return Turn{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Turn{}, storeError(ctx)
	}
	defer tx.Rollback()
	current, err := readSession(ctx, tx, n)
	if err != nil {
		return Turn{}, err
	}
	return lookup(ctx, tx, n, current, op)
}

func (s *Store) Status(ctx context.Context, id SessionID) (Session, error) {
	n, ok := parseID(id)
	if !ok {
		return Session{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Session{}, storeError(ctx)
	}
	defer tx.Rollback()
	return readSession(ctx, tx, n)
}

func (s *Store) List(ctx context.Context, after SessionID, limit int) (SessionPage, error) {
	n := int64(0)
	if after != "" {
		var ok bool
		n, ok = parseID(after)
		if !ok {
			return SessionPage{}, ErrInvalid
		}
	}
	if limit < 1 || limit > MaxPage {
		return SessionPage{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return SessionPage{}, storeError(ctx)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT session_id FROM sessions WHERE session_id > ? ORDER BY session_id LIMIT ?`, n, limit+1)
	if err != nil {
		return SessionPage{}, storeError(ctx)
	}
	ids := make([]int64, 0, limit+1)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return SessionPage{}, schemaError(ctx, err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return SessionPage{}, storeError(ctx)
	}
	out := SessionPage{Sessions: make([]Session, 0, limit), Next: after, More: len(ids) > limit}
	for _, id := range ids[:min(limit, len(ids))] {
		current, err := readSession(ctx, tx, id)
		if err != nil {
			return SessionPage{}, err
		}
		out.Sessions = append(out.Sessions, current)
		out.Next = current.ID
	}
	return out, nil
}

func (s *Store) Read(ctx context.Context, id SessionID, after Revision, limit int) (TurnPage, error) {
	n, ok := parseID(id)
	if !ok || after > MaxTurns || limit < 1 || limit > MaxPage {
		return TurnPage{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return TurnPage{}, storeError(ctx)
	}
	defer tx.Rollback()
	current, err := readSession(ctx, tx, n)
	if err != nil {
		return TurnPage{}, err
	}
	if after > current.Revision {
		return TurnPage{}, ErrInvalid
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+fields+` FROM turns
		WHERE session_id = ? AND revision > ? ORDER BY revision LIMIT ?`, n, after, limit)
	if err != nil {
		return TurnPage{}, storeError(ctx)
	}
	defer rows.Close()
	out := TurnPage{Session: current, Turns: make([]Turn, 0, limit), Next: after}
	for rows.Next() {
		t, err := scanTurn(rows, id)
		if err != nil || t.Revision != out.Next+1 || !validInput(t.input()) {
			return TurnPage{}, schemaError(ctx, err)
		}
		out.Turns = append(out.Turns, t)
		out.Next = t.Revision
	}
	if err := rows.Err(); err != nil {
		return TurnPage{}, storeError(ctx)
	}
	if len(out.Turns) != min(limit, int(current.Revision-after)) {
		return TurnPage{}, ErrCorrupt
	}
	out.More = out.Next < current.Revision
	return out, nil
}
