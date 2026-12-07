package filereview_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/filereview"
	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/scopedread"
)

func TestCheckedReviewRefusesDifferentOpenedWorkspaceBeforeStateInitialization(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	chosen := filepath.Join(base, "chosen project")
	other := filepath.Join(base, "other project")
	state := filepath.Join(base, "private state")
	for _, dir := range []string{chosen, other, state} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const name, original = "guide.md", "An ordinary local file.\n"
	for _, root := range []string{chosen, other} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
	}
	pin, err := scopedread.Open(ctx, chosen)
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	draft := "An explicit replacement.\n"
	r := filereview.Request{Action: filereview.Preview, RunID: "scoped-root-test", Draft: &draft}
	s := filereview.Selection{Root: other, State: state, Target: name, Backend: "files", Create: true}
	if got, err := filereview.ExecuteChecked(ctx, s, r, pin.CheckRoot); !errors.Is(err, scopedread.ErrScope) || got.Reference != nil {
		t.Fatalf("mismatched workspace returned a preview or wrong error: %+v %v", got, err)
	}
	// This nonexistent state path would fail canonicalization if state were
	// inspected before the guard. The selected-root refusal must win.
	missing := s
	missing.State = filepath.Join(state, "not initialized")
	if _, err := filereview.ExecuteChecked(ctx, missing, r, pin.CheckRoot); !errors.Is(err, scopedread.ErrScope) {
		t.Fatalf("state was inspected before the root guard: %v", err)
	}
	if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
		t.Fatalf("mismatched workspace initialized external state: %v %v", entries, err)
	}
	for _, root := range []string{chosen, other} {
		if b, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(b) != original {
			t.Fatalf("workspace file changed on mismatched selection: %v", err)
		}
	}

	s.Root = chosen
	got, err := filereview.ExecuteChecked(ctx, s, r, pin.CheckRoot)
	if err != nil || got.State != journal.Pending || got.Reference == nil ||
		got.Before == nil || *got.Before != original || got.After == nil || *got.After != draft {
		t.Fatalf("same pinned workspace did not retain ordinary review behavior: %+v %v", got, err)
	}
}
