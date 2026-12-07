package workbench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"runtime"
	"strings"
)

// Source takes immutable, scope-bound values. It is read-only. Capture is a
// separate call made only in response to a user's explicit selection.
type Source interface {
	OpenRoot(context.Context, string) (Scope, error)
	Browse(context.Context, Scope, string, int) (Page, error)
	Search(context.Context, Scope, string, int) (Page, error)
	Capture(context.Context, Scope, Selection) (Evidence, error)
}

// FixtureRoot is a synthetic identifier shaped like an absolute path. No
// filesystem access is made, even when a different path is supplied.
func FixtureRoot() string {
	if runtime.GOOS == "windows" {
		return `C:\pa-workbench-demo`
	}
	return "/pa-workbench-demo"
}

type Fixture struct{}

var errFixture = errors.New("outside the immutable mock workspace")

func fixtureScope() Scope {
	return Scope{ID: "workbench-demo", InputRoot: FixtureRoot(), DisplayRoot: FixtureRoot()}
}

func (Fixture) OpenRoot(ctx context.Context, root string) (Scope, error) {
	if err := ctx.Err(); err != nil {
		return Scope{}, err
	}
	if root != FixtureRoot() {
		return Scope{}, errFixture
	}
	return fixtureScope(), nil
}

type fixtureFile struct {
	path, content string
}

func files() []fixtureFile {
	rows := []fixtureFile{
		{"README.md", "# Workbench demo\nalpha overview\n"},
		{"docs/guide.md", "# Guide\nIntro line\nalpha note: 用户明确选择证据。 " + strings.Repeat("demo ", 48) + "\n"},
	}
	for i := 1; i <= 10; i++ {
		rows = append(rows, fixtureFile{fmt.Sprintf("docs/note-%02d.txt", i), "alpha synthetic note\n"})
	}
	return rows
}

func capPage(p Page, limit int) Page {
	if len(p.Rows) > limit {
		p.Rows = p.Rows[:limit]
		p.Truncated = true
	}
	return p
}

func (Fixture) Browse(ctx context.Context, scope Scope, dir string, limit int) (Page, error) {
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	if scope != fixtureScope() || limit < 1 || (dir != "." && dir != "docs") {
		return Page{}, errFixture
	}
	p := Page{ScopeID: scope.ID, Dir: dir}
	if dir == "." {
		p.Rows = append(p.Rows, Row{Path: "docs", Directory: true})
	}
	for _, item := range files() {
		if path.Dir(item.path) == dir {
			p.Rows = append(p.Rows, Row{Path: item.path})
		}
	}
	return capPage(p, limit), nil
}

func (Fixture) Search(ctx context.Context, scope Scope, q string, limit int) (Page, error) {
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	if scope != fixtureScope() || q == "" || limit < 1 {
		return Page{}, errFixture
	}
	if q == "loading-fixture" {
		// Native CI can verify a cancellation without relying on speed or a
		// real filesystem slow path.
		<-ctx.Done()
		return Page{}, ctx.Err()
	}
	p := Page{ScopeID: scope.ID, Dir: ".", Query: q}
	for _, file := range files() {
		for i, line := range strings.Split(strings.TrimSuffix(file.content, "\n"), "\n") {
			if strings.Contains(line, q) {
				p.Rows = append(p.Rows, Row{Path: file.path, Line: i + 1, Snippet: line})
			}
		}
	}
	return capPage(p, limit), nil
}

func (Fixture) Capture(ctx context.Context, scope Scope, s Selection) (Evidence, error) {
	if err := ctx.Err(); err != nil {
		return Evidence{}, err
	}
	if scope != fixtureScope() || s.StartLine < 1 || s.EndLine < s.StartLine ||
		s.EndLine-s.StartLine >= MaxExcerptLines {
		return Evidence{}, errFixture
	}
	for _, file := range files() {
		if file.path != s.Path {
			continue
		}
		lines := strings.SplitAfter(file.content, "\n")
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		if s.EndLine > len(lines) {
			break
		}
		hash := sha256.Sum256([]byte(file.content))
		digest := hex.EncodeToString(hash[:])
		if s.ExpectedDigest != "" && digest != s.ExpectedDigest {
			break
		}
		text := strings.Join(lines[s.StartLine-1:s.EndLine], "")
		if len(text) > MaxExcerptBytes {
			break
		}
		return Evidence{ScopeID: scope.ID, Path: s.Path, StartLine: s.StartLine, EndLine: s.EndLine,
			SourceDigest: digest, Excerpt: text}, nil
	}
	return Evidence{}, errFixture
}
