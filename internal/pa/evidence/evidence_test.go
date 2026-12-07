package evidence

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/scopedread"
)

const selected = "notes/Selected 记录.txt"

func root(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeSource(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(selected)), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func openEvidence(t *testing.T, dir string) *Host {
	t.Helper()
	h, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func TestCapturedRangeIsExactAndReadOnly(t *testing.T) {
	const src = "heading\r\n记录 alpha\r\n\r\nlast without newline"
	dir := root(t)
	writeSource(t, dir, src)
	h := openEvidence(t, dir)
	d, err := h.Capture(t.Context(), Selection{selected, 2, 3, digest(src)})
	want := Snapshot{selected, 2, 3, digest(src), "记录 alpha\r\n\r\n"}
	if err != nil || d.View() != want {
		t.Fatalf("snapshot: %+v %v", d.View(), err)
	}
	copy := d.View()
	copy.Excerpt = "display changes do not modify the retained capture"
	if d.View() != want || h.Recheck(t.Context(), d) != nil {
		t.Fatal("stable original descriptor unavailable")
	}
	last, err := h.Capture(t.Context(), Selection{Path: selected, StartLine: 4, EndLine: 4})
	if err != nil || last.View().Excerpt != "last without newline" {
		t.Fatalf("last line: %+v %v", last.View(), err)
	}
	dirEntries, err := os.ReadDir(filepath.Join(dir, "notes"))
	if err != nil || len(dirEntries) != 1 || dirEntries[0].Name() != filepath.Base(selected) {
		t.Fatalf("evidence added workspace files: %v %v", dirEntries, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "notes" {
		t.Fatalf("evidence added root files: %v %v", entries, err)
	}
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(selected)))
	if err != nil || string(b) != src {
		t.Fatalf("evidence modified source: %v", err)
	}
}

func TestChangesOutsideExcerptBecomeStale(t *testing.T) {
	const src = "original title\nunchanged\n"
	dir := root(t)
	writeSource(t, dir, src)
	h := openEvidence(t, dir)
	req := Selection{selected, 2, 2, digest(src)}
	old, err := h.Capture(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	writeSource(t, dir, "modified title\nunchanged\n")
	if err := h.Recheck(t.Context(), old); !errors.Is(err, ErrStale) {
		t.Fatalf("changed outside excerpt: %v", err)
	}
	if next, err := h.Capture(t.Context(), req); !errors.Is(err, ErrStale) || next.View() != (Snapshot{}) {
		t.Fatalf("changed since preview was captured: %+v %v", next.View(), err)
	}
	if old.View().Excerpt != "unchanged\n" || old.View().SourceDigest != digest(src) {
		t.Fatal("change mutated old snapshot")
	}
	if err := os.Remove(filepath.Join(dir, filepath.FromSlash(selected))); err != nil {
		t.Fatal(err)
	}
	if err := h.Recheck(t.Context(), old); !errors.Is(err, ErrUnverified) {
		t.Fatalf("deleted source verified: %v", err)
	}
}

func TestRangeAndByteLimitsNeverReturnPartialEvidence(t *testing.T) {
	dir := root(t)
	writeSource(t, dir, strings.Repeat("x", MaxExcerptBytes-1)+"\n"+strings.Repeat("y\n", MaxLines+2))
	h := openEvidence(t, dir)
	for _, r := range []Selection{
		{Path: selected, StartLine: 0, EndLine: 0},
		{Path: selected, StartLine: 3, EndLine: 2},
		{Path: selected, StartLine: 1, EndLine: MaxLines + 1},
		{Path: selected, StartLine: 1, EndLine: 1, ExpectedDigest: strings.Repeat("z", 64)},
	} {
		if _, err := h.Capture(t.Context(), r); !errors.Is(err, ErrSelection) {
			t.Fatalf("invalid selection: %v", err)
		}
	}
	if d, err := h.Capture(t.Context(), Selection{Path: selected, StartLine: 1, EndLine: 1}); err != nil || len(d.View().Excerpt) != MaxExcerptBytes {
		t.Fatalf("exact max excerpt: %v", err)
	}
	if d, err := h.Capture(t.Context(), Selection{Path: selected, StartLine: 1, EndLine: 2}); !errors.Is(err, ErrLimit) || d.View() != (Snapshot{}) {
		t.Fatalf("partial excerpt: %v", err)
	}
	if d, err := h.Capture(t.Context(), Selection{Path: selected, StartLine: 2, EndLine: MaxLines + 1}); err != nil ||
		strings.Count(d.View().Excerpt, "\n") != MaxLines {
		t.Fatalf("exact max lines: %v", err)
	}
	writeSource(t, dir, "final newline\n")
	if _, err := h.Capture(t.Context(), Selection{Path: selected, StartLine: 1, EndLine: 2}); !errors.Is(err, ErrRange) {
		t.Fatalf("unexpected lines past EOF: %v", err)
	}
	writeSource(t, dir, strings.Repeat("x", scopedread.MaxFileBytes+1))
	if _, err := h.Capture(t.Context(), Selection{Path: selected, StartLine: 1, EndLine: 1}); !errors.Is(err, ErrLimit) {
		t.Fatalf("oversize source: %v", err)
	}
}

func TestExplicitScopeAndCancellation(t *testing.T) {
	dir := root(t)
	writeSource(t, dir, "synthetic text\n")
	h := openEvidence(t, dir)
	req := Selection{Path: selected, StartLine: 1, EndLine: 1}
	d, err := h.Capture(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	another := openEvidence(t, dir)
	if err := another.Recheck(t.Context(), d); !errors.Is(err, ErrUnverified) {
		t.Fatalf("accepted descriptor of another host: %v", err)
	}
	if err := h.Recheck(t.Context(), Descriptor{}); !errors.Is(err, ErrUnverified) {
		t.Fatalf("accepted empty descriptor: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.Capture(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("ignored canceled capture: %v", err)
	}
	if err := h.Recheck(ctx, d); !errors.Is(err, context.Canceled) {
		t.Fatalf("ignored canceled verification: %v", err)
	}
	for _, path := range []string{"../outside.txt", "notes/./file.txt", ".git/config", filepath.Join(dir, "notes", "anything")} {
		if _, err := h.Capture(t.Context(), Selection{Path: path, StartLine: 1, EndLine: 1}); err == nil {
			t.Fatalf("accepted unsafe selection %q", path)
		}
	}
	writeSource(t, dir, "invalid\x00text")
	if _, err := h.Capture(t.Context(), req); !errors.Is(err, scopedread.ErrText) {
		t.Fatalf("accepted non-text selection: %v", err)
	}
}

func TestLinkedSourceExcluded(t *testing.T) {
	dir, another := root(t), root(t)
	writeSource(t, another, "synthetic file outside the selected root\n")
	link := filepath.Join(dir, filepath.FromSlash(selected))
	if err := os.Symlink(filepath.Join(another, filepath.FromSlash(selected)), link); err != nil {
		t.Skipf("test host cannot create link fixture: %v", err)
	}
	h := openEvidence(t, dir)
	if d, err := h.Capture(t.Context(), Selection{Path: selected, StartLine: 1, EndLine: 1}); err == nil || d.View() != (Snapshot{}) {
		t.Fatal("linked file appeared in captured evidence")
	}
}
