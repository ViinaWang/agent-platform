package sessionclient

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionstore"
)

func setupTextCommit(t *testing.T, init bool) (Client, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private #会话")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	c, err := Select(dir)
	if err != nil {
		t.Fatal(err)
	}
	if init {
		if err := c.Initialize(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	return c, dir
}

func TestCommitTextExactPairSurvivesReopen(t *testing.T) {
	ctx := t.Context()
	c, dir := setupTextCommit(t, true)
	s, err := c.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const user = "Synthetic question: 仓颉\r\n"
	const answer = "Synthetic final answer.\r\nAdditional text.\n"
	op := NewOperationID()
	want := contracts.Turn{SessionID: s.ID, Revision: 1, OperationID: op, UserText: user, AssistantText: answer}
	if got, err := c.CommitText(ctx, s.ID, s.Revision, op, user, answer); err != nil || got != want {
		t.Fatalf("commit = %+v %v", got, err)
	}
	reopened, err := Select(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Lookup reconciles a result if an earlier caller lost its reply. It
	// cannot generate text, invoke a provider or advance the revision.
	if got, err := reopened.Lookup(ctx, s.ID, op); err != nil || got != want {
		t.Fatalf("lookup = %+v %v", got, err)
	}
	if got, err := reopened.CommitText(ctx, s.ID, s.Revision, op, user, answer); err != nil || got != want {
		t.Fatalf("exact retry = %+v %v", got, err)
	}
	for _, tc := range []struct {
		op              contracts.OperationID
		user, assistant string
	}{
		{op, user, "different answer"},
		{op, "different question", answer},
		{NewOperationID(), user, answer},
	} {
		if _, err := reopened.CommitText(ctx, s.ID, s.Revision, tc.op, tc.user, tc.assistant); !errors.Is(err, sessionstore.ErrConflict) {
			t.Fatalf("accepted conflicting contents or revision: %v", err)
		}
	}
	p, err := reopened.Read(ctx, s.ID, 0, 2)
	if err != nil || p.Session.Revision != 1 || len(p.Turns) != 1 || p.Turns[0] != want {
		t.Fatalf("committed page = %+v %v", p, err)
	}
	mock, err := reopened.CommitMock(ctx, s.ID, 1, NewOperationID(), "another synthetic question", true)
	if err != nil || mock.Revision != 2 || mock.AssistantText != MockResponse {
		t.Fatalf("existing explicit mock mode changed: %+v %v", mock, err)
	}
}

func TestCommitTextRejectsIncompleteInvalidAndCanceledPairs(t *testing.T) {
	ctx := t.Context()
	c, _ := setupTextCommit(t, true)
	s, err := c.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	op := NewOperationID()
	for _, pair := range [][2]string{
		{"", "answer"}, {"question", ""}, {"question", " \t\n"},
		{"\xff", "answer"}, {"question", "text\x00tail"},
		{strings.Repeat("x", MaxTextBytes+1), "answer"},
		{"question", strings.Repeat("x", MaxTextBytes+1)},
	} {
		if _, err := c.CommitText(ctx, s.ID, 0, op, pair[0], pair[1]); !errors.Is(err, sessionstore.ErrInvalid) {
			t.Fatalf("invalid pair admitted: %v", err)
		}
	}
	for _, invalid := range []contracts.OperationID{"", "not-the-host-id"} {
		if _, err := c.CommitText(ctx, s.ID, 0, invalid, "question", "answer"); !errors.Is(err, sessionstore.ErrInvalid) {
			t.Fatalf("invalid operation ID admitted: %v", err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.CommitText(cancelled, s.ID, 0, op, "question", "answer"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled commit: %v", err)
	}
	if _, err := c.Lookup(ctx, s.ID, op); !errors.Is(err, sessionstore.ErrNotFound) {
		t.Fatalf("invalid operation appears committed: %v", err)
	}
	p, err := c.Read(ctx, s.ID, 0, MaxPage)
	if err != nil || p.Session.Revision != 0 || len(p.Turns) != 0 {
		t.Fatalf("invalid request changed revision: %+v %v", p, err)
	}
}

func TestCommitTextNeverInitializesOrMixesReviewReceipts(t *testing.T) {
	ctx := t.Context()
	c, dir := setupTextCommit(t, false)
	const user, answer = "question", "answer"
	if _, err := c.CommitText(ctx, "s0000000000000001", 0, NewOperationID(), user, answer); !errors.Is(err, sessionstore.ErrNotFound) {
		t.Fatalf("commit attempted with uninitialized private storage: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("commit created an implicit database: %v %v", entries, err)
	}
	if err := c.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	s, err := c.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	store, err := sessionstore.Open(ctx, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	op := NewOperationID()
	// Put an existing separate review receipt on a synthetic storage turn
	// to check CommitText cannot match or attach that other record.
	receipt := strings.Repeat("a", 64)
	existing, appendErr := store.Append(ctx, sessionstore.SessionID(s.ID), 0, sessionstore.TurnInput{
		OperationID: sessionstore.OperationID(op), UserText: user, AssistantText: answer, ReviewReceiptRef: receipt,
	})
	if err := errors.Join(appendErr, store.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CommitText(ctx, s.ID, 0, op, user, answer); !errors.Is(err, sessionstore.ErrConflict) {
		t.Fatalf("existing review receipt matched a new text-only action: %v", err)
	}
	if got, err := c.Lookup(ctx, s.ID, op); err != nil || got != turn(existing) {
		t.Fatalf("existing stored record changed: %+v %v", got, err)
	}
	out, err := c.CommitText(ctx, s.ID, 1, NewOperationID(), user, answer)
	if err != nil || out.Revision != 2 || out.ReviewReceiptRef != "" {
		t.Fatalf("receipt mixed into text-only turn: %+v %v", out, err)
	}
}
