package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ViinaWang/agent-platform/internal/pa/filereview"
	"github.com/ViinaWang/agent-platform/internal/pa/journal"
)

func waitFilePanel(t *testing.T, f *filePanel) {
	t.Helper()
	timer := time.After(8*time.Second)
	select {
	case v := <-f.pending:
		f.stop()
		f.pending, f.stop = nil, nil
		f.resolve(v)
	case <-timer:
		t.Fatal("selected file panel did not report an outcome")
	}
}

func requireFileText(t *testing.T, path, exact string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || string(b) != exact {
		t.Fatalf("selected file text=%q (%v)", b, err)
	}
}

func TestSelectedFilePanelSeparatesReviewAndExactApply(t *testing.T) {
	root, state := t.TempDir(), t.TempDir()
	target := filepath.Join(root, "docs", "Guide.md")
	if err := os.Mkdir(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("before\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f := &filePanel{root: root, state: state, path: "docs/Guide.md", create: true, draft: "after\n"}
	f.open(t.Context(), false)
	waitFilePanel(t, f)
	if f.status != filePreviewReady || f.mayApply || !f.showing {
		t.Fatalf("unexpected preview status %q", f.status)
	}
	f.decide(t.Context(), filereview.Apply)
	if f.pending != nil {
		t.Fatal("preview alone enabled Apply")
	}
	// A mutable text widget is not the reviewed candidate.
	f.draft = "different candidate\n"
	f.decide(t.Context(), filereview.Approve)
	waitFilePanel(t, f)
	if f.status != fileApproved || !f.mayApply {
		t.Fatalf("unexpected approved status %q", f.status)
	}
	requireFileText(t, target, "before\n")
	f.decide(t.Context(), filereview.Apply)
	waitFilePanel(t, f)
	if f.status != fileApplied || f.mayApply {
		t.Fatalf("unexpected applied status %q", f.status)
	}
	requireFileText(t, target, "after\n")
	f.decide(t.Context(), filereview.Apply)
	if f.pending != nil {
		t.Fatal("apply capability survived consumption")
	}
}

func TestSelectedFilePanelDoesNotPromoteStatusOrClippedReview(t *testing.T) {
	f := &filePanel{action: filereview.Status}
	f.resolve(fileResult{reply: filereview.Reply{RunID: "recorded", State: journal.Approved}})
	if f.mayApply || f.status == fileApproved {
		t.Fatal("status lookup enabled an apply action")
	}
	f = &filePanel{action: filereview.Preview}
	before := string(make([]byte, maxReviewBytes+1))
	after := "replacement"
	f.resolve(fileResult{reply: filereview.Reply{RunID: "large", State: journal.Pending,
		Reference: &filereview.Reference{}, Before: &before, After: &after}})
	if f.showing || f.mayApply || f.snapshot.Before != nil {
		t.Fatal("clipped preview could be approved")
	}
}
