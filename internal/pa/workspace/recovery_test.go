package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
)

// Exercise both edges of the effect: neither a README that still matches the
// old bytes nor one that already matches the requested bytes proves completion.
func TestRestartDoesNotInferOutcomeFromFile(t *testing.T) {
	for _, contents := range []string{"before", "after"} {
		t.Run(contents, func(t *testing.T) {
			dir, state := t.TempDir(), t.TempDir()
			path := filepath.Join(dir, target)
			if err := os.WriteFile(path, []byte("before"), 0600); err != nil {
				t.Fatal(err)
			}
			w, err := Open(dir, state)
			if err != nil {
				t.Fatal(err)
			}
			p, err := w.Prepare("run", 9, target, "after")
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Decide(p, true); err != nil {
				t.Fatal(err)
			}
			if err := w.log.Begin(p.id, p.binding); err != nil {
				t.Fatal(err)
			}
			// Simulate termination after intent, either side of the rename.
			if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			w, err = Open(dir, state)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			s, err := w.Status("run", 9)
			if err != nil || s != journal.Uncertain {
				t.Fatalf("status = %q, %v", s, err)
			}
			next, err := w.Prepare("run", 9, target, "after")
			if err != nil {
				t.Fatal(err)
			}
			if w.Apply(next) == nil || w.Decide(next, true) == nil {
				t.Fatal("unresolved intent was replayable")
			}
			if now, err := w.Read(target); err != nil || now != contents {
				t.Fatalf("recovery modified the working tree: %q, %v", now, err)
			}
		})
	}
}

func TestReadRejectsLinkEvenInsideWorkspace(t *testing.T) {
	dir, state := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "source.txt"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("source.txt", filepath.Join(dir, target)); err != nil {
		t.Skipf("host cannot create a symbolic link: %v", err)
	}
	w, err := Open(dir, state)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := w.Read(target); !errors.Is(err, policy.ErrScope) {
		t.Fatalf("linked target: %v", err)
	}
}
