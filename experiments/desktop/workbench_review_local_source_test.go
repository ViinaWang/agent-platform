package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/workbench"
)

func TestAttachRequiresExactLiveDescriptor(t *testing.T) {
	ctx := t.Context()
	first, second := t.TempDir(), t.TempDir()
	const file = "source.txt"
	for _, root := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(root, file), []byte("outside the selected line\r\nselected source\r\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	src := &localWorkbenchSource{}
	defer src.Close()
	scope, err := src.OpenRoot(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	e, err := src.Capture(ctx, scope, workbench.Selection{Path: file, StartLine: 2, EndLine: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*workbench.Evidence){
		func(v *workbench.Evidence) { v.Excerpt += "outside content" },
		func(v *workbench.Evidence) { v.Path = "other.txt" },
		func(v *workbench.Evidence) { v.StartLine-- },
		func(v *workbench.Evidence) { v.EndLine++ },
		func(v *workbench.Evidence) { v.SourceDigest = strings.Repeat("0", 64) },
		func(v *workbench.Evidence) { v.ScopeID = "other" },
	} {
		copy := e
		change(&copy)
		if link, err := src.Attach(ctx, scope, copy); link != nil || !errors.Is(err, errWBREvidenceUnavailable) {
			t.Fatalf("changed visible evidence linked: %v", err)
		}
	}
	link, err := src.Attach(ctx, scope, e)
	if err != nil {
		t.Fatal(err)
	}
	// Even the identical visible data from a fresh capture has a new live
	// descriptor. The older link may not apply or transfer permissions.
	if _, err := src.Capture(ctx, scope, workbench.Selection{Path: file, StartLine: 2, EndLine: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := link.Preview(ctx, workbenchReviewTarget{}, "old", "draft"); !errors.Is(err, errWBREvidenceUnavailable) {
		t.Fatalf("superseded link accepted: %v", err)
	}
	link, err = src.Attach(ctx, scope, e)
	if err != nil {
		t.Fatal(err)
	}
	next, err := src.OpenRoot(ctx, second)
	if err != nil || next.ID == scope.ID {
		t.Fatalf("did not replace old scope: %v", err)
	}
	for _, s := range []workbench.Scope{scope, next} {
		if current, err := src.Attach(ctx, s, e); current != nil || !errors.Is(err, errWBREvidenceUnavailable) {
			t.Fatalf("old evidence crossed scopes: %v", err)
		}
	}
	if _, err := link.Preview(ctx, workbenchReviewTarget{}, "previous-scope", "draft"); !errors.Is(err, errWBREvidenceUnavailable) {
		t.Fatalf("closed scope link accepted: %v", err)
	}
}
