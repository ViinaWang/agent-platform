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

type fixture struct {
	w          *workspace.Workspace
	dir, state string
}

func setup(t *testing.T) fixture {
	t.Helper()
	dir, state := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	w, err := workspace.Open(dir, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	return fixture{w, dir, state}
}

func proposal(t *testing.T, w *workspace.Workspace, text string) workspace.Proposal {
	t.Helper()
	p, err := w.Prepare("demo", 1, "README.md", text)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReviewDecisionAndApplyAreSeparate(t *testing.T) {
	f := setup(t)
	w := f.w
	p := proposal(t, w, "reviewed\n")
	if p.ID() == "" || p.Path() != "README.md" || p.Version() != policy.Digest("original\n") || p.Before() != "original\n" || p.After() != "reviewed\n" {
		t.Fatal("review is not bound to original and replacement")
	}
	if err := w.Apply(p); err == nil {
		t.Fatal("applied before approval")
	}
	if err := w.Decide(p, true); err != nil {
		t.Fatal(err)
	}
	if now, _ := w.Read(p.Path()); now != p.Before() {
		t.Fatal("approval wrote a file")
	}
	other := proposal(t, w, "not reviewed")
	if err := w.Apply(other); err == nil {
		t.Fatal("approval reused with different content")
	}
	if err := w.Apply(p); err != nil {
		t.Fatal(err)
	}
	if now, _ := w.Read(p.Path()); now != p.After() {
		t.Fatal("reviewed replacement not on disk")
	}
	if err := w.Apply(p); err == nil {
		t.Fatal("double apply")
	}
	w2, err := workspace.Open(f.dir, f.state)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()
	if s, err := w2.Status("demo", 1); s != journal.Applied || err != nil {
		t.Fatalf("reopen = %q, %v", s, err)
	}
}

func TestNoWriteOnRejectionStaleOrWrongWorkspace(t *testing.T) {
	for _, tc := range []string{"reject", "stale", "other"} {
		t.Run(tc, func(t *testing.T) {
			f := setup(t)
			w := f.w
			p := proposal(t, w, "replacement")
			want, state := "original\n", journal.Rejected
			switch tc {
			case "reject":
				if err := w.Decide(p, false); err != nil {
					t.Fatal(err)
				}
				if w.Decide(p, true) == nil {
					t.Fatal("overwrote rejection")
				}
			case "stale":
				if err := w.Decide(p, true); err != nil {
					t.Fatal(err)
				}
				want, state = "user edit", journal.Stale
				if err := os.WriteFile(filepath.Join(f.dir, "README.md"), []byte(want), 0600); err != nil {
					t.Fatal(err)
				}
			case "other":
				other := setup(t)
				if !errors.Is(other.w.Decide(p, true), policy.ErrScope) || !errors.Is(other.w.Apply(p), policy.ErrScope) {
					t.Fatal("cross-workspace grant")
				}
				state = journal.Pending
			}
			if w.Apply(p) == nil {
				t.Fatal("unexpected write")
			}
			if s, err := w.Status("demo", 1); err != nil || s != state {
				t.Fatalf("state = %q, %v", s, err)
			}
			if now, err := w.Read("README.md"); err != nil || now != want {
				t.Fatalf("content = %q %v", now, err)
			}
		})
	}
}

func TestBoundedTextScope(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"", "notes.txt", "../notes.txt", "./README.md", "docs/README.md"} {
		if _, err := f.w.Read(path); !errors.Is(err, policy.ErrScope) {
			t.Fatalf("read(%q): %v", path, err)
		}
	}
	for _, bad := range []string{"a\x00b", "\xff", strings.Repeat("a", policy.MaxBytes+1)} {
		if _, err := f.w.Prepare("demo", 1, "README.md", bad); !errors.Is(err, policy.ErrScope) {
			t.Fatal("accepted invalid replacement")
		}
	}
	if w, err := workspace.Open(f.dir, f.dir); err == nil {
		w.Close()
		t.Fatal("journal in visible workspace")
	}
}

func TestNonRegularAndBinaryTargets(t *testing.T) {
	f := setup(t)
	path := filepath.Join(f.dir, "README.md")
	if err := os.WriteFile(path, []byte{0, 1, 2}, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.w.Read("README.md"); !errors.Is(err, policy.ErrScope) {
		t.Fatal("accepted binary target")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := f.w.Read("README.md"); !errors.Is(err, policy.ErrScope) {
		t.Fatal("accepted directory")
	}
}
