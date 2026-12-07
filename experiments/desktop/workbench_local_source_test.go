package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/workbench"
)

func TestLocalWorkbenchUsesExplicitSingleReadOnlyRoot(t *testing.T) {
	ctx := context.Background()
	a, b := t.TempDir(), t.TempDir()
	const path = "guide.txt"
	const before = "header\r\nNeedle=[.*] 仓颉\r\n"
	for root, text := range map[string]string{a: before, b: "unselected other root\n"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := &localWorkbenchSource{}
	defer s.Close()
	if _, err := s.Search(ctx, workbench.Scope{}, "Needle=[.*]", 2); !errors.Is(err, errWorkbenchScope) {
		t.Fatal("search started without an explicit selection")
	}
	first, err := s.OpenRoot(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	browse, err := s.Browse(ctx, first, ".", 2)
	if err != nil || len(browse.Rows) != 1 || browse.Rows[0].Path != path {
		t.Fatalf("wrong browse result: %+v, %v", browse, err)
	}
	search, err := s.Search(ctx, first, "Needle=[.*]", 2)
	if err != nil || len(search.Rows) != 1 || search.Rows[0].Line != 2 {
		t.Fatalf("wrong search result: %+v, %v", search, err)
	}
	excerpt, err := s.Capture(ctx, first, workbench.Selection{Path: path, StartLine: 2, EndLine: 2})
	if err != nil || excerpt.Excerpt != "Needle=[.*] 仓颉\r\n" || len(excerpt.SourceDigest) != 64 {
		t.Fatalf("wrong evidence result: %+v, %v", excerpt, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.OpenRoot(canceled, b); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled root selection returned %v", err)
	}
	if _, err := s.Search(ctx, first, "Needle", 2); err != nil {
		t.Fatal("late cancelled selection displaced the active root", err)
	}

	second, err := s.OpenRoot(ctx, b)
	if err != nil || second.ID == first.ID {
		t.Fatalf("root generation not replaced: %+v, %v", second, err)
	}
	if _, err := s.Capture(ctx, first, workbench.Selection{Path: path, StartLine: 2, EndLine: 2}); !errors.Is(err, errWorkbenchScope) {
		t.Fatalf("old selection was readable in the new root: %v", err)
	}
	search, err = s.Search(ctx, second, "Needle", 2)
	if err != nil || len(search.Rows) != 0 {
		t.Fatalf("selected roots were not isolated: %+v, %v", search, err)
	}
	if got, err := os.ReadFile(filepath.Join(a, path)); err != nil || string(got) != before {
		t.Fatalf("read actions changed workspace bytes: %v", err)
	}
	s.Close()
	if _, err := s.OpenRoot(ctx, a); !errors.Is(err, errWorkbenchScope) {
		t.Fatal("closed adapter reopened a scope", err)
	}
}
