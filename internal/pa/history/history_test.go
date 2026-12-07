package history

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

func create(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(t.Context(), dir, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func begin(t *testing.T, s *Store, session uint64) Summary {
	t.Helper()
	r, err := s.Begin(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestHistoryReopenCursorAndScope(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s := create(t, dir)
	x, other, y := begin(t, s, 101), begin(t, s, 202), begin(t, s, 101)
	if _, err := s.Append(ctx, 202, x.Run, 2, Delta); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-session append: %v", err)
	}
	if _, err := s.Append(ctx, 101, x.Run, 3, Delta); !errors.Is(err, ErrConflict) {
		t.Fatalf("sequence gap: %v", err)
	}
	for i, kind := range []Kind{Delta, Completed} {
		if _, err := s.Append(ctx, 101, x.Run, uint64(i+2), kind); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Append(ctx, 101, x.Run, 4, Delta); !errors.Is(err, ErrConflict) {
		t.Fatalf("append after terminal: %v", err)
	}
	first, err := s.Read(ctx, 101, x.Run, 0, 2)
	if err != nil || !first.More || first.Next != 2 || first.Run.State != Done {
		t.Fatalf("first page: %+v %v", first, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next, err := s.Read(ctx, 101, x.Run, first.Next, 1)
	want := []Event{{Sequence: 3, Kind: Completed}}
	if err != nil || next.More || next.Next != 3 || !reflect.DeepEqual(next.Events, want) {
		t.Fatalf("resumed page: %+v %v", next, err)
	}
	if _, err := s.Read(ctx, 101, x.Run, 4, 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("out of range cursor: %v", err)
	}
	p, err := s.List(ctx, 101, 0, 1)
	if err != nil || !p.More || p.Next != x.Run || len(p.Runs) != 1 {
		t.Fatalf("list first: %+v %v", p, err)
	}
	p, err = s.List(ctx, 101, p.Next, 1)
	if err != nil || p.More || p.Next != y.Run || !reflect.DeepEqual(p.Runs, []Summary{y}) {
		t.Fatalf("list second: %+v %v", p, err)
	}
	if _, err := s.Status(ctx, 101, other.Run); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-session status: %v", err)
	}
	if _, err := s.Read(ctx, 101, other.Run, 0, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-session read: %v", err)
	}
}

func TestHistoryConcurrentAppendAndLogicalCorruption(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s := create(t, dir)
	r := begin(t, s, 1)
	other, err := Open(ctx, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	var n atomic.Int32
	var wg sync.WaitGroup
	for _, writer := range []*Store{s, other} {
		wg.Go(func() {
			if _, err := writer.Append(ctx, r.Session, r.Run, 2, Delta); err == nil {
				n.Add(1)
			} else if !errors.Is(err, ErrConflict) {
				t.Errorf("append: %v", err)
			}
		})
	}
	wg.Wait()
	if n.Load() != 1 {
		t.Fatalf("successful writers: %d", n.Load())
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE sequence = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Status(ctx, r.Session, r.Run); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("invalid order: %v", err)
	}
	if _, err := other.List(ctx, r.Session, 0, 10); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("list leaked corrupt state: %v", err)
	}
}

func TestHistoryOpenRejectsUnknownAndCorruptState(t *testing.T) {
	ctx := t.Context()
	noCreate := t.TempDir()
	if s, err := Open(ctx, noCreate, false); err == nil {
		s.Close()
		t.Fatal("database silently created")
	}
	for _, sql := range []string{`PRAGMA user_version = 99`, `DROP INDEX runs_in_session`, `CREATE TABLE other (i INTEGER)`} {
		t.Run(sql, func(t *testing.T) {
			dir := t.TempDir()
			s := create(t, dir)
			if _, err := s.db.ExecContext(t.Context(), sql); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if reopened, err := Open(t.Context(), dir, false); !errors.Is(err, ErrCorrupt) {
				if reopened != nil {
					reopened.Close()
				}
				t.Fatalf("unexpected open: %v", err)
			}
		})
	}
	if err := os.WriteFile(filepath.Join(noCreate, databaseName), []byte("not a database"), 0600); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(ctx, noCreate, false); !errors.Is(err, ErrCorrupt) {
		if s != nil {
			s.Close()
		}
		t.Fatalf("corrupt database open: %v", err)
	}
}
