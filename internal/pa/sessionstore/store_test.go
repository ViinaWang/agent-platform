package sessionstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

func openTest(t *testing.T, dir string, create bool) *Store {
	t.Helper()
	s, err := Open(t.Context(), dir, create)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func privateDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(t.TempDir(), "private-")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func createTest(t *testing.T, s *Store) Session {
	t.Helper()
	out, err := s.Create(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func fixture() TurnInput {
	return TurnInput{OperationID: NewOperationID(), UserText: "Synthetic question\r\n你好", AssistantText: "Synthetic response\n"}
}

func addTest(t *testing.T, s *Store, id SessionID, expected Revision, in TurnInput) Turn {
	t.Helper()
	got, err := s.Append(t.Context(), id, expected, in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCommittedConversationReopenAndExactRetry(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "private #记录")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s := openTest(t, dir, true)
	one, other := createTest(t, s), createTest(t, s)
	in := fixture()
	in.ReviewReceiptRef = strings.Repeat("a", 64)
	first := addTest(t, s, one.ID, 0, in)
	second := addTest(t, s, one.ID, 1, fixture())
	if first.SessionID != one.ID || first.Revision != 1 || first.input() != in || second.Revision != 2 {
		t.Fatal("committed text or identity changed")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, false)
	again, err := s.Append(ctx, one.ID, 0, in)
	if err != nil || again != first {
		t.Fatalf("exact retry: %+v %v", again, err)
	}
	found, err := s.LookupOperation(ctx, one.ID, in.OperationID)
	if err != nil || found != first {
		t.Fatalf("look up prior operation: %+v %v", found, err)
	}
	if _, err := s.LookupOperation(ctx, other.ID, in.OperationID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("operation unexpectedly resolved in another session: %v", err)
	}
	for _, changed := range []TurnInput{
		{in.OperationID, "different", in.AssistantText, in.ReviewReceiptRef},
		{in.OperationID, in.UserText, "different", in.ReviewReceiptRef},
		{in.OperationID, in.UserText, in.AssistantText, strings.Repeat("b", 64)},
	} {
		if _, err := s.Append(ctx, one.ID, 2, changed); !errors.Is(err, ErrConflict) {
			t.Fatalf("reused operation identity: %v", err)
		}
	}
	if _, err := s.Append(ctx, one.ID, 1, fixture()); !errors.Is(err, ErrConflict) {
		t.Fatalf("new operation with stale revision: %v", err)
	}
	p, err := s.Read(ctx, one.ID, 0, 1)
	if err != nil || p.Session.Revision != 2 || !p.More || p.Next != 1 || !reflect.DeepEqual(p.Turns, []Turn{first}) {
		t.Fatalf("first turn page: %+v %v", p, err)
	}
	p, err = s.Read(ctx, one.ID, p.Next, 1)
	if err != nil || p.More || p.Next != 2 || !reflect.DeepEqual(p.Turns, []Turn{second}) {
		t.Fatalf("second turn page: %+v %v", p, err)
	}
	a, err := s.List(ctx, "", 1)
	if err != nil || a.Next != one.ID || !a.More || !reflect.DeepEqual(a.Sessions, []Session{{one.ID, 2}}) {
		t.Fatalf("first session page: %+v %v", a, err)
	}
	a, err = s.List(ctx, a.Next, 1)
	if err != nil || a.More || a.Next != other.ID || !reflect.DeepEqual(a.Sessions, []Session{other}) {
		t.Fatalf("second session page: %+v %v", a, err)
	}
}

func TestWritersRaceAndFailedRevisionUpdateRollsBack(t *testing.T) {
	ctx := t.Context()
	dir := privateDir(t)
	a, b := openTest(t, dir, true), openTest(t, dir, false)
	session := createTest(t, a)
	results := make(chan error, 2)
	var g sync.WaitGroup
	for _, s := range []*Store{a, b} {
		g.Go(func() {
			_, err := s.Append(ctx, session.ID, 0, fixture())
			results <- err
		})
	}
	g.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrConflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatal("competing writes did not produce exactly one revision")
	}

	// Inject a storage failure after row insert but before revision update.
	// This is an isolated fixture in a disposable private database.
	if _, err := a.db.ExecContext(ctx, `CREATE TRIGGER force_fixture_failure BEFORE UPDATE ON sessions
		BEGIN SELECT RAISE(ABORT, 'synthetic private diagnostic'); END`); err != nil {
		t.Fatal(err)
	}
	in := fixture()
	if _, err := a.Append(ctx, session.ID, 1, in); !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "synthetic private diagnostic") {
		t.Fatalf("unsafe failure: %v", err)
	}
	if _, err := b.LookupOperation(ctx, session.ID, in.OperationID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("incomplete turn leaked across transaction: %v", err)
	}
	if got, err := b.Status(ctx, session.ID); err != nil || got.Revision != 1 {
		t.Fatalf("partial revision: %+v %v", got, err)
	}
	if _, err := a.db.ExecContext(ctx, `DROP TRIGGER force_fixture_failure`); err != nil {
		t.Fatal(err)
	}
	addTest(t, a, session.ID, 1, in)
}

func TestPrivateInputValidationAndCancellation(t *testing.T) {
	ctx := t.Context()
	dir := privateDir(t)
	if runtime.GOOS != "windows" {
		openDir := filepath.Join(dir, "shared")
		if err := os.Mkdir(openDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(openDir, 0755); err != nil {
			t.Fatal(err)
		}
		if s, err := Open(ctx, openDir, true); !errors.Is(err, ErrInvalid) {
			if s != nil {
				s.Close()
			}
			t.Fatalf("nonprivate directory: %v", err)
		}
	}
	if _, err := Open(ctx, dir, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("database created on read or wrong error: %v", err)
	}
	s := openTest(t, dir, true)
	if _, err := Open(ctx, dir, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("allowed state reinitialization: %v", err)
	}
	r := createTest(t, s)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Append(cancelled, r.ID, 0, fixture()); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled append: %v", err)
	}
	valid := fixture()
	for _, bad := range []TurnInput{
		{"synthetic-token", valid.UserText, valid.AssistantText, ""},
		{valid.OperationID, "", valid.AssistantText, ""},
		{valid.OperationID, valid.UserText, " \n\t", ""},
		{valid.OperationID, "not\x00text", valid.AssistantText, ""},
		{valid.OperationID, "\xff", valid.AssistantText, ""},
		{valid.OperationID, strings.Repeat("a", MaxTextBytes+1), valid.AssistantText, ""},
		{valid.OperationID, valid.UserText, valid.AssistantText, strings.Repeat("F", 64)},
	} {
		if _, err := s.Append(ctx, r.ID, 0, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid turn: %v", err)
		}
	}
	if got, err := s.Status(ctx, r.ID); err != nil || got.Revision != 0 {
		t.Fatalf("failed request changed the session: %+v %v", got, err)
	}
	if _, err := s.Read(ctx, r.ID, 1, 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("out-of-bounds read: %v", err)
	}
	if _, err := s.List(ctx, "", MaxPage+1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unbounded page: %v", err)
	}
	valid.UserText = strings.Repeat("a", MaxTextBytes)
	addTest(t, s, r.ID, 0, valid)
}

func TestCorruptStateAndUnknownSchemaAreNotReinitialized(t *testing.T) {
	ctx := t.Context()
	dir := privateDir(t)
	s := openTest(t, dir, true)
	session := createTest(t, s)
	addTest(t, s, session.ID, 0, fixture())
	if _, err := s.db.ExecContext(ctx, `DELETE FROM turns`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(ctx, session.ID, 0, 1); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("inconsistent turn count: %v", err)
	}
	if _, err := s.Append(ctx, session.ID, 1, fixture()); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("advanced inconsistent revision: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if reopened, err := Open(ctx, dir, false); !errors.Is(err, ErrCorrupt) {
		if reopened != nil {
			reopened.Close()
		}
		t.Fatalf("unsupported database: %v", err)
	}
	other := privateDir(t)
	if err := os.WriteFile(filepath.Join(other, databaseName), []byte("synthetic invalid database"), 0600); err != nil {
		t.Fatal(err)
	}
	if reopened, err := Open(ctx, other, false); !errors.Is(err, ErrCorrupt) {
		if reopened != nil {
			reopened.Close()
		}
		t.Fatalf("corrupt database: %v", err)
	}
}

func TestStorageErrorsDistinguishAvailabilityFromCorruption(t *testing.T) {
	for _, e := range []sqlite3.ErrorCode{sqlite3.BUSY, sqlite3.LOCKED, sqlite3.IOERR, sqlite3.READONLY} {
		if err := schemaError(t.Context(), e); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("temporary database failure reported as corruption: %v", err)
		}
	}
	for _, e := range []sqlite3.ErrorCode{sqlite3.CORRUPT, sqlite3.NOTADB} {
		if err := schemaError(t.Context(), e); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("invalid database not reported as corruption: %v", err)
		}
	}
}
