package journal

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestSQLiteIntentClaimIsExclusiveAcrossConnections(t *testing.T) {
	dir := t.TempDir()
	first, err := OpenSQLite(dir, "pair", true)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := OpenSQLite(dir, "pair", false)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := first.Decide(id, bind, true); err != nil {
		t.Fatal(err)
	}
	var claimed atomic.Int32
	var wg sync.WaitGroup
	for _, log := range []*SQLiteLog{first, second} {
		wg.Go(func() {
			if err := log.Begin(id, bind); err == nil {
				claimed.Add(1)
			} else if !errors.Is(err, ErrConflict) {
				t.Errorf("claim failed unexpectedly: %v", err)
			}
		})
	}
	wg.Wait()
	if claimed.Load() != 1 {
		t.Fatalf("claimants: %d", claimed.Load())
	}
	third, err := OpenSQLite(dir, "pair", false)
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	if s, err := third.Inspect(id); s != Uncertain || err != nil {
		t.Fatalf("reopen = %q %v", s, err)
	}
	if err := third.Begin(id, bind); !errors.Is(err, ErrConflict) {
		t.Fatalf("uncertain intent replayable: %v", err)
	}
}

func TestSQLiteRunAndDecisionRollBackTogether(t *testing.T) {
	dir := t.TempDir()
	l, err := OpenSQLite(dir, "pair", true)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	// A failed event insert must not leave the stable run identity claimed.
	if err := l.transition(id, bind, Pending, Applied, 1); err == nil {
		t.Fatal("invalid first event was committed")
	}
	if got, err := l.Inspect(id); got != Pending || err != nil {
		t.Fatalf("transaction left partial run: %q %v", got, err)
	}
	if err := l.Decide(id, bind, false); err != nil {
		t.Fatal(err)
	}
	if err := l.Begin(id, bind); !errors.Is(err, ErrConflict) {
		t.Fatalf("rejection did not block intent: %v", err)
	}
}

func TestSQLiteExistingStateMustMatchVersionSchemaAndIdentity(t *testing.T) {
	for _, tc := range []struct{ name, mut string }{
		{"schema-version", "PRAGMA user_version = 7"},
		{"unexpected-table", "CREATE TABLE other (x INTEGER)"},
		{"missing-table", "DROP TABLE events"},
		{"foreign-state", "UPDATE metadata SET identity = 'other'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			l, err := OpenSQLite(dir, "pair", true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := l.db.Exec(tc.mut); err != nil {
				t.Fatal(err)
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			l, err = OpenSQLite(dir, "pair", false)
			if l != nil {
				l.Close()
			}
			if !errors.Is(err, ErrCorrupt) {
				t.Fatalf("accepted invalid state: %v", err)
			}
		})
	}
	dir := t.TempDir()
	if l, err := OpenSQLite(dir, "pair", false); err == nil {
		l.Close()
		t.Fatal("reopen silently initialized missing state")
	}
	if err := os.WriteFile(filepath.Join(dir, sqliteFile), []byte("not a state database"), 0600); err != nil {
		t.Fatal(err)
	}
	if l, err := OpenSQLite(dir, "pair", false); !errors.Is(err, ErrCorrupt) {
		if l != nil {
			l.Close()
		}
		t.Fatalf("accepted invalid database: %v", err)
	}
}

func TestSQLiteUnexpectedEventOrderFailsClosed(t *testing.T) {
	l, err := OpenSQLite(t.TempDir(), "pair", true)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.Decide(id, bind, true); err != nil {
		t.Fatal(err)
	}
	if _, err := l.db.Exec("INSERT INTO events VALUES (?, 3, 'applied')", id); err != nil {
		t.Fatal(err)
	}
	if got, err := l.Inspect(id); got != Uncertain || !errors.Is(err, ErrCorrupt) {
		t.Fatalf("invalid event stream = %q %v", got, err)
	}
	if err := l.Begin(id, bind); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("invalid event stream became permission: %v", err)
	}
}
