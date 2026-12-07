package sessionclient

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionstore"
)

const (
	describeDB = "pa-conversations.sqlite3"
	unknownSession contracts.SessionID = "s7fffffffffffffff"
)

func selectDescribeFixture(t *testing.T) (Client, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private 记录")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	c, err := Select(dir)
	if err != nil {
		t.Fatal(err)
	}
	return c, dir
}

func TestDescribeExactSessionAndRevisionWithoutChanges(t *testing.T) {
	ctx := t.Context()
	c, dir := selectDescribeFixture(t)
	if err := c.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := c.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Describe(ctx, a.ID); err != nil || got != a || got.Revision != 0 {
		t.Fatalf("empty selected conversation = %+v %v", got, err)
	}
	for i := range 2 {
		if _, err := c.CommitText(ctx, a.ID, contracts.Revision(i), NewOperationID(), "fixture question", "fixture answer"); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(filepath.Join(dir, describeDB))
	if err != nil {
		t.Fatal(err)
	}
	want := contracts.Session{ID: a.ID, Revision: 2}
	reopened, err := Select(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.Describe(ctx, a.ID); err != nil || got != want {
		t.Fatalf("reopened selected conversation = %+v %v", got, err)
	}
	if got, err := reopened.Describe(ctx, b.ID); err != nil || got != b {
		t.Fatalf("selected unrelated empty conversation = %+v %v", got, err)
	}
	if got, err := reopened.Describe(ctx, unknownSession); !errors.Is(err, sessionstore.ErrNotFound) || got != (contracts.Session{}) {
		t.Fatalf("unknown session = %+v %v", got, err)
	}
	after, err := os.ReadFile(filepath.Join(dir, describeDB))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("describing changed the stored conversation database: %v", err)
	}
}

func TestDescribeUnavailableIsNotUnknownAndNeverInitializes(t *testing.T) {
	ctx := t.Context()
	c, dir := selectDescribeFixture(t)
	if got, err := c.Describe(ctx, unknownSession); !errors.Is(err, sessionstore.ErrUnavailable) ||
		errors.Is(err, sessionstore.ErrNotFound) || got != (contracts.Session{}) {
		t.Fatalf("missing database = %+v %v", got, err)
	}
	if contents, err := os.ReadDir(dir); err != nil || len(contents) != 0 {
		t.Fatalf("describing initialized state: %v %v", contents, err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Describe(ctx, unknownSession); !errors.Is(err, sessionstore.ErrUnavailable) ||
		got != (contracts.Session{}) || strings.Contains(err.Error(), dir) {
		t.Fatalf("unavailable selected directory = %+v %v", got, err)
	}
}

func TestDescribeRedactsInvalidInputsAndCorruptStore(t *testing.T) {
	ctx := t.Context()
	c, dir := selectDescribeFixture(t)
	const invalid = "invalid-selected-id-fixture"
	if err := c.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Describe(ctx, invalid); !errors.Is(err, sessionstore.ErrInvalid) ||
		got != (contracts.Session{}) || strings.Contains(err.Error(), invalid) {
		t.Fatalf("invalid selection = %+v %v", got, err)
	}
	c, dir = selectDescribeFixture(t)
	const damaged = "synthetic unreadable database"
	if err := os.WriteFile(filepath.Join(dir, describeDB), []byte(damaged), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Describe(ctx, unknownSession); !errors.Is(err, sessionstore.ErrCorrupt) ||
		got != (contracts.Session{}) || strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), damaged) {
		t.Fatalf("corrupt selection = %+v %v", got, err)
	}
}

func TestDescribePreservesCancellationAndDeadline(t *testing.T) {
	c, dir := selectDescribeFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := c.Describe(ctx, unknownSession); !errors.Is(err, context.Canceled) || got != (contracts.Session{}) {
		t.Fatalf("canceled describe = %+v %v", got, err)
	}
	expired, stop := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer stop()
	if got, err := c.Describe(expired, unknownSession); !errors.Is(err, context.DeadlineExceeded) || got != (contracts.Session{}) {
		t.Fatalf("expired describe = %+v %v", got, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("cancellation caused state changes: %v %v", entries, err)
	}
}
