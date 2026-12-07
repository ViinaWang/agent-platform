package workspace_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
	"github.com/ViinaWang/agent-platform/internal/pa/workspace"
)

func TestRestoreForApplyRequiresPriorExactApproval(t *testing.T) {
	f := setup(t)
	p := proposal(t, f.w, "reviewed")
	restore := func(w *workspace.Workspace, path, text, digest string) (workspace.Proposal, error) {
		return w.RestoreForApply("demo", 1, path, text, digest)
	}
	for _, version := range []string{"invalid", strings.ToUpper(p.Version()), strings.Repeat("z", 64)} {
		if _, err := restore(f.w, p.Path(), p.After(), version); !errors.Is(err, policy.ErrScope) {
			t.Fatalf("version %q: %v", version, err)
		}
	}
	if _, err := restore(f.w, "other.txt", p.After(), p.Version()); !errors.Is(err, policy.ErrScope) {
		t.Fatalf("out of scope: %v", err)
	}
	if _, err := restore(f.w, p.Path(), p.After(), p.Version()); !errors.Is(err, journal.ErrConflict) {
		t.Fatalf("unapproved: %v", err)
	}
	if err := f.w.Decide(p, true); err != nil {
		t.Fatal(err)
	}
	w2, err := workspace.Open(f.dir, f.state)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()
	for _, tc := range []struct{ text, digest string }{
		{"different", p.Version()},
		{p.After(), policy.Digest("other base")},
	} {
		if _, err := restore(w2, p.Path(), tc.text, tc.digest); !errors.Is(err, journal.ErrConflict) {
			t.Fatalf("mismatched binding: %v", err)
		}
	}
	restored, err := restore(w2, p.Path(), p.After(), p.Version())
	if err != nil {
		t.Fatal(err)
	}
	if err := w2.Decide(restored, true); !errors.Is(err, journal.ErrConflict) {
		t.Fatalf("restored proposal could decide: %v", err)
	}
	if err := w2.Apply(restored); err != nil {
		t.Fatal(err)
	}
	if got, err := w2.Read(p.Path()); got != p.After() || err != nil {
		t.Fatalf("after apply = %q, %v", got, err)
	}
}

func TestRestoreForApplyDurablyRejectsStaleContent(t *testing.T) {
	f := setup(t)
	p := proposal(t, f.w, "requested")
	if err := f.w.Decide(p, true); err != nil {
		t.Fatal(err)
	}
	const externalEdit = "saved by user"
	if err := os.WriteFile(filepath.Join(f.dir, p.Path()), []byte(externalEdit), 0600); err != nil {
		t.Fatal(err)
	}
	w2, err := workspace.Open(f.dir, f.state)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()
	restored, err := w2.RestoreForApply("demo", 1, p.Path(), p.After(), p.Version())
	if err != nil {
		t.Fatal(err)
	}
	if err := w2.Apply(restored); !errors.Is(err, workspace.ErrStale) {
		t.Fatalf("stale apply: %v", err)
	}
	if s, err := f.w.Status("demo", 1); s != journal.Stale || err != nil {
		t.Fatalf("state = %q, %v", s, err)
	}
	if after, err := w2.Read(p.Path()); after != externalEdit || err != nil {
		t.Fatalf("after stale = %q, %v", after, err)
	}
}
