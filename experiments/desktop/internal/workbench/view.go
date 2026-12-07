// Package workbench is a read-only UI boundary. It cannot open files, attach
// evidence, run tools or change a workspace; a host implements Source.
package workbench

import (
	"encoding/hex"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxRows = 8
	MaxRootBytes = 4096
	MaxPathBytes = 1024
	MaxQueryBytes = 256
	MaxSnippetRunes = 160
	MaxExcerptBytes = 8 << 10
	MaxExcerptLines = 32
)

type Scope struct {
	ID string
	InputRoot string
	DisplayRoot string
}

type Row struct {
	Path string
	Directory bool
	Line int
	Snippet string
	Truncated bool
	SourceDigest string // optional expectation from a scoped search
}

type Page struct {
	ScopeID string
	Dir string
	Query string
	Rows []Row
	Truncated bool
}

type Selection struct {
	Path string
	StartLine, EndLine int // inclusive, 1-based
	ExpectedDigest string
}

type Evidence struct {
	ScopeID string
	Path string
	StartLine, EndLine int
	SourceDigest string
	Excerpt string
}

type Action string

const (
	Choose Action = "choose"
	Browse Action = "browse"
	Search Action = "search"
	Capture Action = "capture"
)

type Request struct {
	Action Action
	Root string
	Scope Scope
	Dir, Query string
	Selection Selection
	generation uint64
}

type Model struct {
	generation uint64
	pending Request
	Scope Scope
	Results Page
	Selected Evidence
	Status string
}

const (
	ChoosePrompt = "Choose a workspace root"
	Ready = "Workspace root selected"
	Loading = "Loading from selected root"
	Canceled = "Canceled. No result selected."
	Failed = "Request refused or no longer available"
	InvalidResult = "Result did not match the selected scope"
)

func (m *Model) Pending() bool { return m.pending.Action != "" }

func (m *Model) cancelRequest() {
	m.generation++
	m.pending = Request{}
	m.Selected = Evidence{}
}

func (m *Model) begin(r Request) Request {
	m.cancelRequest()
	r.generation = m.generation
	m.pending, m.Status = r, Loading
	if r.Action != Capture {
		m.Results = Page{}
	}
	return r
}

func (m *Model) BeginChoose(root string) (Request, bool) {
	m.Scope = Scope{}
	m.Results = Page{}
	if len(root) > MaxRootBytes || !filepath.IsAbs(root) || !inertInput(root) {
		m.cancelRequest()
		m.Status = "Choose an absolute workspace path"
		return Request{}, false
	}
	return m.begin(Request{Action: Choose, Root: root}), true
}

func (m *Model) BeginBrowse(dir string) (Request, bool) {
	if m.Pending() || m.Scope.ID == "" || !relative(dir, true) {
		return Request{}, false
	}
	// Apart from re-opening the known root, only an already visible child
	// can become the next directory from this view.
	if dir != "." {
		found := false
		for _, row := range m.Results.Rows {
			if row.Path == dir && row.Directory {
				found = true
				break
			}
		}
		if !found {
			return Request{}, false
		}
	}
	return m.begin(Request{Action: Browse, Scope: m.Scope, Dir: dir}), true
}

func (m *Model) BeginSearch(query string) (Request, bool) {
	if m.Pending() || m.Scope.ID == "" {
		return Request{}, false
	}
	query = strings.TrimSpace(query)
	if query == "" || len(query) > MaxQueryBytes || !inertInput(query) {
		m.Status = "Enter a bounded, single-line search term"
		return Request{}, false
	}
	return m.begin(Request{Action: Search, Scope: m.Scope, Dir: ".", Query: query}), true
}

func (m *Model) BeginCapture(row Row) (Request, bool) {
	if m.Pending() || m.Scope.ID == "" || m.Results.ScopeID != m.Scope.ID {
		return Request{}, false
	}
	for _, item := range m.Results.Rows {
		if item != row || item.Directory {
			continue
		}
		line := max(item.Line, 1)
		selection := Selection{Path: item.Path, StartLine: line, EndLine: line, ExpectedDigest: item.SourceDigest}
		return m.begin(Request{Action: Capture, Scope: m.Scope, Selection: selection}), true
	}
	return Request{}, false
}

func (m *Model) ClearEvidence() {
	if m.Selected.ScopeID != "" {
		m.Selected = Evidence{}
		m.Status = "Local evidence selection cleared"
	}
}

func (m *Model) Cancel() {
	if m.Pending() {
		m.cancelRequest()
		m.Status = Canceled
	}
}

func (m *Model) accept(r Request) bool {
	if r.generation == 0 || r != m.pending {
		return false
	}
	m.pending = Request{}
	return true
}

func (m *Model) Reject(r Request) {
	if m.accept(r) {
		m.Status = Failed
	}
}

func (m *Model) SetScope(r Request, scope Scope) {
	if r.Action != Choose || !m.accept(r) {
		return
	}
	if scope.ID == "" || len(scope.ID) > 256 || !inertInput(scope.ID) ||
		scope.InputRoot != r.Root || scope.DisplayRoot == "" || len(scope.DisplayRoot) > MaxRootBytes ||
		!filepath.IsAbs(scope.DisplayRoot) || !inertInput(scope.DisplayRoot) {
		m.Status = InvalidResult
		return
	}
	m.Scope, m.Status = scope, Ready
}

func (m *Model) SetPage(r Request, page Page) {
	if (r.Action != Browse && r.Action != Search) || !m.accept(r) {
		return
	}
	if m.Scope.ID == "" || r.Scope != m.Scope || page.ScopeID != r.Scope.ID ||
		page.Dir != r.Dir || page.Query != r.Query || len(page.Rows) > MaxRows {
		m.Status = InvalidResult
		return
	}
	type rowKey struct {
		path string
		line int
	}
	seen := make(map[rowKey]bool, len(page.Rows))
	out := make([]Row, 0, len(page.Rows))
	for _, row := range page.Rows {
		key := rowKey{path: row.Path, line: row.Line}
		switch {
		case !relative(row.Path, false), seen[key], row.SourceDigest != "" && !digest(row.SourceDigest):
			m.Status = InvalidResult
			return
		case r.Action == Browse &&
			(path.Dir(row.Path) != r.Dir || row.Line != 0 || row.Snippet != "" || row.Truncated):
			m.Status = InvalidResult
			return
		case r.Action == Search && (row.Directory || row.Line < 1 || !utf8.ValidString(row.Snippet) || len(row.Snippet) > 8192):
			m.Status = InvalidResult
			return
		}
		seen[key] = true
		if utf8.RuneCountInString(row.Snippet) > MaxSnippetRunes {
			index := 0
			for i := range row.Snippet {
				if index == MaxSnippetRunes {
					row.Snippet, row.Truncated = row.Snippet[:i], true
					break
				}
				index++
			}
		}
		out = append(out, row)
	}
	page.Rows = out
	m.Results = page
	m.Status = "Workspace results ready"
	if len(page.Rows) == 0 {
		m.Status = "No matching results"
	}
}

func (m *Model) SetEvidence(r Request, e Evidence) {
	if r.Action != Capture || !m.accept(r) {
		return
	}
	want := r.Selection
	if m.Scope.ID == "" || r.Scope != m.Scope || e.ScopeID != r.Scope.ID ||
		e.Path != want.Path || e.StartLine != want.StartLine || e.EndLine != want.EndLine ||
		e.StartLine < 1 || e.EndLine < e.StartLine || e.EndLine-e.StartLine >= MaxExcerptLines ||
		!digest(e.SourceDigest) || (want.ExpectedDigest != "" && e.SourceDigest != want.ExpectedDigest) ||
		len(e.Excerpt) == 0 || len(e.Excerpt) > MaxExcerptBytes || !utf8.ValidString(e.Excerpt) ||
		strings.ContainsRune(e.Excerpt, 0) || len(strings.Split(strings.TrimSuffix(e.Excerpt, "\n"), "\n")) != e.EndLine-e.StartLine+1 {
		m.Status = InvalidResult
		return
	}
	m.Selected, m.Status = e, "Evidence selected locally"
}

func relative(p string, root bool) bool {
	return (root || p != ".") && len(p) <= MaxPathBytes && fs.ValidPath(p) &&
		!strings.ContainsAny(p, "\\:") && inertInput(p)
}

func inertInput(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsGraphic(r) })
}

func digest(v string) bool {
	if len(v) != 64 || v != strings.ToLower(v) {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil
}
