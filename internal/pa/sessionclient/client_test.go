package sessionclient

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionstore"
)

func TestExplicitMockCommitSurvivesReopenWithoutDuplication(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	c, err := Select(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, err := c.Create(t.Context())
	if err != nil || s.Revision != 0 {
		t.Fatalf("create: %+v (%v)", s, err)
	}
	op := NewOperationID()
	const text = "local fixture: 仓颉"
	if _, err := c.CommitMock(t.Context(), s.ID, 0, op, text, false); !errors.Is(err, ErrOptIn) {
		t.Fatalf("mock ran without selected permission: %v", err)
	}
	one, err := c.CommitMock(t.Context(), s.ID, 0, op, text, true)
	if err != nil || one.Revision != 1 || one.AssistantText != MockResponse {
		t.Fatalf("explicit mock commit: %+v (%v)", one, err)
	}
	reopened, err := Select(dir)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := reopened.CommitMock(t.Context(), s.ID, 0, op, text, true)
	if err != nil || repeat != one {
		t.Fatalf("replay duplicated or changed turn: %+v (%v)", repeat, err)
	}
	if _, err := reopened.CommitMock(t.Context(), s.ID, 0, op, "different content", true); !errors.Is(err, sessionstore.ErrConflict) {
		t.Fatalf("divergent operation replay: %v", err)
	}
	p, err := reopened.Read(t.Context(), s.ID, 0, MaxPage)
	if err != nil || p.Session.Revision != 1 || p.Next != 0 || p.More || len(p.Turns) != 1 || p.Turns[0] != one {
		t.Fatalf("reopened page: %+v (%v)", p, err)
	}
	looked, err := reopened.Lookup(t.Context(), s.ID, op)
	if err != nil || looked != one {
		t.Fatalf("read-only lookup changed the result: %+v (%v)", looked, err)
	}
}

func TestProjectionRejectsNonAdjacentCommittedTurn(t *testing.T) {
	id := contracts.SessionID("opaque")
	page := sessionstore.TurnPage{Session: sessionstore.Session{ID: sessionstore.SessionID(id), Revision: 2},
		Turns: []sessionstore.Turn{{SessionID: sessionstore.SessionID(id), Revision: 2}}, Next: 2}
	if _, err := checkedPage(page, id, 0, MaxPage); !errors.Is(err, ErrProjection) {
		t.Fatalf("gapped source was treated as committed history: %v", err)
	}
}

func TestCancelledInitializationDoesNotClaimAStateFile(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dir := t.TempDir()
	c, err := Select(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Initialize(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled init: %v", err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("state claimed after cancellation: %v (%v)", files, err)
	}
}
