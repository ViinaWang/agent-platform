package scopedread

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
)

func fixtureWrite(t *testing.T, root, name, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func openFixture(t *testing.T, root string) *Host {
	t.Helper()
	host, err := Open(t.Context(), root)
	if err != nil {
		t.Fatalf("open local fixture scope: %v", err)
	}
	t.Cleanup(func() { _ = host.Close() })
	return host
}

func TestCanonicalReadAndLiteralSearch(t *testing.T) {
	root := t.TempDir()
	const first = "one\r\nneedle 仓颉\r\nlast"
	fixtureWrite(t, root, "docs/Guide.md", first)
	fixtureWrite(t, root, "notes.txt", "needle elsewhere\n")
	h := openFixture(t, root)

	page, err := h.Read(t.Context(), contracts.ReadRequest{Path: "docs/Guide.md", MaxLines: 1})
	if err != nil || page.Digest != fmt.Sprintf("%x", sha256.Sum256([]byte(first))) ||
		!reflect.DeepEqual(page.Lines, []contracts.Line{{Number: 1, Text: "one\r\n"}}) ||
		page.NextLine != 2 || !page.Truncated {
		t.Fatalf("first page=%+v, err=%v", page, err)
	}
	page, err = h.Read(t.Context(), contracts.ReadRequest{Path: "docs/Guide.md", StartLine: 2})
	if err != nil || page.Truncated || page.NextLine != 0 ||
		!reflect.DeepEqual(page.Lines, []contracts.Line{{Number: 2, Text: "needle 仓颉\r\n"}, {Number: 3, Text: "last"}}) {
		t.Fatalf("last page=%+v, err=%v", page, err)
	}
	if _, err := h.Read(t.Context(), contracts.ReadRequest{Path: "docs/guide.md"}); !errors.Is(err, ErrScope) {
		t.Fatalf("noncanonical spelling was admitted: %v", err)
	}
	if _, err := h.Read(t.Context(), contracts.ReadRequest{Path: "docs/Guide.md", MaxBytes: 2}); !errors.Is(err, ErrLimit) {
		t.Fatalf("partial line provided: %v", err)
	}

	ls, err := h.List(t.Context(), contracts.ListRequest{Path: ".", MaxEntries: 1})
	if err != nil || !ls.Truncated || !reflect.DeepEqual(ls.Entries, []contracts.Entry{{Path: "docs", Kind: "directory"}}) {
		t.Fatalf("list=%+v, err=%v", ls, err)
	}
	match, err := h.Search(t.Context(), contracts.SearchRequest{Path: ".", Query: "needle", MaxHits: 1})
	if err != nil || !match.Truncated || !reflect.DeepEqual(match.Hits, []contracts.Match{{
		Path: "docs/Guide.md", Line: contracts.Line{Number: 2, Text: "needle 仓颉\r\n"},
	}}) {
		t.Fatalf("search=%+v, err=%v", match, err)
	}
	m, err := h.Search(t.Context(), contracts.SearchRequest{Path: ".", Query: "."})
	if err != nil || len(m.Hits) != 0 || m.Truncated {
		t.Fatalf("query was interpreted as a regex: %+v, err=%v", m, err)
	}
}

func TestProtectedAndNonTextPathsAreNotRead(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{".env", ".Git/config", "token.json", "private.pem"} {
		fixtureWrite(t, root, name, "private marker")
	}
	fixtureWrite(t, root, "docs/visible.md", "visible marker")
	fixtureWrite(t, root, "binary.txt", "private marker\x00")
	fixtureWrite(t, root, "invalid.txt", "private marker\xff")
	fixtureWrite(t, root, "controls.txt", "private marker\x1b")
	h := openFixture(t, root)
	for _, path := range []string{".env", ".Git/config", "token.json", "private.pem", "../outside", "/outside", `docs\visible.md`, "CON.txt", "docs/.."} {
		if _, err := h.Read(t.Context(), contracts.ReadRequest{Path: path}); !errors.Is(err, ErrRequest) {
			t.Fatalf("protected or syntactically unsafe path was accepted: %q (%v)", path, err)
		}
	}
	for _, path := range []string{"binary.txt", "invalid.txt", "controls.txt"} {
		if _, err := h.Read(t.Context(), contracts.ReadRequest{Path: path}); !errors.Is(err, ErrText) {
			t.Fatalf("nontext content accepted: %q (%v)", path, err)
		}
	}
	out, err := h.Search(t.Context(), contracts.SearchRequest{Path: ".", Query: "private marker"})
	if err != nil || len(out.Hits) != 0 {
		t.Fatalf("search read prohibited text: %+v, %v", out, err)
	}
	list, err := h.List(t.Context(), contracts.ListRequest{Path: "."})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list.Entries {
		if strings.HasPrefix(e.Path, ".") || e.Path == "private.pem" || e.Path == "token.json" {
			t.Fatal("list exposed a protected name")
		}
	}
}

func TestNoLinksAreFollowed(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	fixtureWrite(t, outside, "note.md", "outside marker")
	h := openFixture(t, root)
	t.Run("symlinks", func(t *testing.T) {
		if err := os.Symlink(outside, filepath.Join(root, "linked-dir")); err != nil {
			t.Skipf("local fixture platform does not permit a directory symlink: %v", err)
		}
		if err := os.Symlink(filepath.Join(outside, "note.md"), filepath.Join(root, "linked-file.md")); err != nil {
			t.Skipf("local fixture platform does not permit a file symlink: %v", err)
		}
		for _, p := range []string{"linked-dir/note.md", "linked-file.md"} {
			if _, err := h.Read(t.Context(), contracts.ReadRequest{Path: p}); !errors.Is(err, ErrScope) {
				t.Fatalf("link followed at %q: %v", p, err)
			}
		}
	})
	t.Run("hardlink", func(t *testing.T) {
		if err := os.Link(filepath.Join(outside, "note.md"), filepath.Join(root, "hard.md")); err != nil {
			t.Skipf("local fixture platform does not support creating this hard link: %v", err)
		}
		if _, err := h.Read(t.Context(), contracts.ReadRequest{Path: "hard.md"}); !errors.Is(err, ErrScope) {
			t.Fatalf("multiple-link file was read: %v", err)
		}
	})
	s, err := h.Search(t.Context(), contracts.SearchRequest{Path: ".", Query: "outside marker"})
	if err != nil || len(s.Hits) != 0 {
		t.Fatalf("linked file data was returned: %+v, %v", s, err)
	}
	ls, err := h.List(t.Context(), contracts.ListRequest{Path: "."})
	if err != nil || len(ls.Entries) != 0 {
		t.Fatalf("linked entries were returned: %+v, %v", ls, err)
	}
}

func TestBoundsAndCancellation(t *testing.T) {
	root := t.TempDir()
	fixtureWrite(t, root, "long-line.txt", strings.Repeat("x", MaxLineBytes+1))
	fixtureWrite(t, root, "too-large.txt", strings.Repeat("x", MaxFileBytes+1))
	h := openFixture(t, root)
	for _, path := range []string{"long-line.txt", "too-large.txt"} {
		if _, err := h.Read(t.Context(), contracts.ReadRequest{Path: path}); !errors.Is(err, ErrLimit) {
			t.Fatalf("out-of-bound text accepted: %q, %v", path, err)
		}
	}
	if _, err := h.Search(t.Context(), contracts.SearchRequest{Path: ".", Query: "x\ny"}); !errors.Is(err, ErrRequest) {
		t.Fatalf("multiline query accepted: %v", err)
	}
	s, err := h.Search(t.Context(), contracts.SearchRequest{Path: ".", Query: "x"})
	if err != nil || !s.Truncated || len(s.Hits) != 0 {
		t.Fatalf("oversize text wasn't surfaced as truncated: %+v, %v", s, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Open(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatalf("open couldn't cancel: %v", err)
	}
	if r, err := h.Read(ctx, contracts.ReadRequest{Path: "long-line.txt"}); !errors.Is(err, context.Canceled) || len(r.Lines) != 0 {
		t.Fatalf("read yielded cancelled output: %+v, %v", r, err)
	}
	if r, err := h.List(ctx, contracts.ListRequest{Path: "."}); !errors.Is(err, context.Canceled) || len(r.Entries) != 0 {
		t.Fatalf("list yielded cancelled output: %+v, %v", r, err)
	}
	if r, err := h.Search(ctx, contracts.SearchRequest{Path: ".", Query: "x"}); !errors.Is(err, context.Canceled) || len(r.Hits) != 0 {
		t.Fatalf("search yielded cancelled output: %+v, %v", r, err)
	}
}

func TestRawDirectoryCapAndBoundaryComparison(t *testing.T) {
	root := t.TempDir()
	const crowded = "crowded"
	if err := os.Mkdir(filepath.Join(root, crowded), fs.ModePerm); err != nil {
		t.Fatal(err)
	}
	for n := 0; n <= maxDirectoryEntries; n++ {
		fixtureWrite(t, root, fmt.Sprintf("%s/%04d.txt", crowded, n), "fixture")
	}
	h := openFixture(t, root)
	if _, err := h.List(t.Context(), contracts.ListRequest{Path: crowded}); !errors.Is(err, ErrLimit) {
		t.Fatalf("over-cap raw list should fail: %v", err)
	}
	s, err := h.Search(t.Context(), contracts.SearchRequest{Path: crowded, Query: "fixture"})
	if err != nil || !s.Truncated || len(s.Hits) != 0 {
		t.Fatalf("search exposed unordered partial results: %+v, %v", s, err)
	}
	op, done := h.op(t.Context())
	defer done()
	f, err := h.root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	op.volume ^= 1 // Exercise the denial without a mount or privileged operation.
	if !errors.Is(op.verify(f, false), ErrScope) {
		t.Fatal("a different filesystem boundary was accepted")
	}
}

func TestGlobalDirectoryBudgetExhaustionIsSticky(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	fixtureWrite(t, root, "pair/a.txt", "a")
	fixtureWrite(t, root, "pair/b.txt", "b")
	h := openFixture(t, root)
	empty, err := h.root.OpenRoot("empty")
	if err != nil {
		t.Fatal(err)
	}
	defer empty.Close()
	pair, err := h.root.OpenRoot("pair")
	if err != nil {
		t.Fatal(err)
	}
	defer pair.Close()

	op, done := h.op(t.Context())
	defer done()
	op.entryLeft = 1
	if rows, err := op.entries(empty); err != nil || len(rows) != 0 || op.entryLeft != 1 {
		t.Fatalf("empty directory with remaining budget: rows=%d left=%d err=%v", len(rows), op.entryLeft, err)
	}
	if rows, err := op.entries(pair); !errors.Is(err, ErrLimit) || len(rows) != 0 || op.entryLeft != 0 {
		t.Fatalf("exhaustion changed budget or returned partial entries: rows=%d left=%d err=%v", len(rows), op.entryLeft, err)
	}
	for _, dir := range []*os.Root{empty, pair, h.root} {
		if rows, err := op.entries(dir); !errors.Is(err, ErrLimit) || len(rows) != 0 || op.entryLeft != 0 {
			t.Fatalf("spent budget allowed another enumeration: rows=%d left=%d err=%v", len(rows), op.entryLeft, err)
		}
	}
	s := search{op: op, query: "a", hitsLeft: 1, outputLeft: MaxOutputBytes}
	if err := s.visit(h.root, "."); err != nil || !s.stopped || !s.out.Truncated || len(s.out.Hits) != 0 {
		t.Fatalf("spent budget did not stop recursion: %+v, %v", s.out, err)
	}
}
