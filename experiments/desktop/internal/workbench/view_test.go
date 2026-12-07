package workbench

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func modelWithScope(t *testing.T) Model {
	t.Helper()
	m := Model{}
	start, ok := m.BeginChoose(FixtureRoot())
	if !ok {
		t.Fatal("fixture root refused")
	}
	scope, err := (Fixture{}).OpenRoot(t.Context(), FixtureRoot())
	if err != nil {
		t.Fatal(err)
	}
	m.SetScope(start, scope)
	return m
}

func resultPage(t *testing.T, m *Model) (Request, Page) {
	t.Helper()
	search, ok := m.BeginSearch("alpha")
	if !ok {
		t.Fatal("search refused")
	}
	rows, err := (Fixture{}).Search(t.Context(), search.Scope, search.Query, MaxRows)
	if err != nil {
		t.Fatal(err)
	}
	return search, rows
}

func TestRequiresRootAndExplicitEvidenceChoice(t *testing.T) {
	m := Model{}
	if _, ok := m.BeginSearch("alpha"); ok {
		t.Fatal("searched without a chosen scope")
	}
	m = modelWithScope(t)
	if _, ok := m.BeginBrowse("docs"); ok {
		t.Fatal("opened a folder absent from displayed results")
	}
	browse, ok := m.BeginBrowse(".")
	if !ok {
		t.Fatal("scope did not permit browse")
	}
	rows, err := (Fixture{}).Browse(t.Context(), browse.Scope, browse.Dir, MaxRows)
	if err != nil {
		t.Fatal(err)
	}
	m.SetPage(browse, rows)
	if m.Selected.ScopeID != "" || len(m.Results.Rows) != 2 {
		t.Fatal("browse selected evidence without consent")
	}
	if _, ok := m.BeginCapture(m.Results.Rows[0]); ok {
		t.Fatal("captured evidence from a directory")
	}
	search, hits := resultPage(t, &m)
	m.SetPage(search, hits)
	match := m.Results.Rows[1]
	if match.Path != "docs/guide.md" || match.Line != 3 || !match.Truncated || !m.Results.Truncated || m.Selected.ScopeID != "" {
		t.Fatalf("missed result scope or bounds: %+v", match)
	}
	fabricated := match
	fabricated.Line++
	if _, ok := m.BeginCapture(fabricated); ok {
		t.Fatal("captured a line not in the current result")
	}
	capture, ok := m.BeginCapture(match)
	if !ok {
		t.Fatal("could not explicitly select a hit")
	}
	ev, err := (Fixture{}).Capture(t.Context(), capture.Scope, capture.Selection)
	if err != nil {
		t.Fatal(err)
	}
	m.SetEvidence(capture, ev)
	if m.Selected.Path != match.Path || m.Selected.StartLine != 3 ||
		!strings.Contains(m.Selected.Excerpt, "用户明确选择证据。") || len(m.Selected.Excerpt) <= len(match.Snippet) {
		t.Fatalf("selected the abbreviated snippet instead of the exact excerpt: %+v", m.Selected)
	}
	m.ClearEvidence()
	if m.Selected.ScopeID != "" {
		t.Fatal("cleared selection still present")
	}
}

func TestCancelSupersededAndCrossScopeResults(t *testing.T) {
	m := modelWithScope(t)
	old, rows := resultPage(t, &m)
	m.Cancel()
	m.SetPage(old, rows)
	m.Reject(old)
	if len(m.Results.Rows) > 0 || m.Status != Canceled {
		t.Fatal("canceled result leaked back into the view")
	}
	next, fresh := resultPage(t, &m)
	m.SetPage(old, rows)
	if !m.Pending() || len(m.Results.Rows) > 0 {
		t.Fatal("stale generation superseded the current search")
	}
	fresh.ScopeID = "other"
	m.SetPage(next, fresh)
	if m.Pending() || len(m.Results.Rows) > 0 || m.Status != InvalidResult {
		t.Fatal("cross-scope result was rendered")
	}
}

func TestValidationIsAtomic(t *testing.T) {
	for _, patch := range []func(*Page){
		func(p *Page) { p.Rows[1].Path = "../other" },
		func(p *Page) { p.Rows[1] = p.Rows[0] },
		func(p *Page) { p.Rows[1].Line = 0 },
		func(p *Page) { p.Query = "other" },
		func(p *Page) { p.Rows = make([]Row, MaxRows+1) },
	} {
		m := modelWithScope(t)
		req, page := resultPage(t, &m)
		patch(&page)
		m.SetPage(req, page)
		if len(m.Results.Rows) != 0 || m.Status != InvalidResult {
			t.Fatal("rendered part of a malformed page")
		}
	}
}

func TestCaptureCannotSubstitutePathScopeRangeOrDigest(t *testing.T) {
	for _, patch := range []func(*Evidence){
		func(e *Evidence) { e.Path = "README.md" },
		func(e *Evidence) { e.ScopeID = "other" },
		func(e *Evidence) { e.EndLine++ },
		func(e *Evidence) { e.SourceDigest = strings.Repeat("1", 64) },
		func(e *Evidence) { e.Excerpt = strings.Repeat("x", MaxExcerptBytes+1) },
		func(e *Evidence) { e.Excerpt = "extra\nline\n" },
	} {
		m := modelWithScope(t)
		req, page := resultPage(t, &m)
		match := page.Rows[1]
		truth, err := (Fixture{}).Capture(t.Context(), req.Scope, Selection{Path: match.Path, StartLine: match.Line, EndLine: match.Line})
		if err != nil {
			t.Fatal(err)
		}
		page.Rows[1].SourceDigest = truth.SourceDigest
		m.SetPage(req, page)
		r, ok := m.BeginCapture(m.Results.Rows[1])
		if !ok {
			t.Fatal("cannot capture match")
		}
		patch(&truth)
		m.SetEvidence(r, truth)
		if m.Selected.ScopeID != "" || m.Status != InvalidResult {
			t.Fatalf("unbound selected evidence: %+v", truth)
		}
	}
}

func TestFakeSearchRespectsCancel(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	stop()
	_, err := (Fixture{}).Search(ctx, fixtureScope(), "loading-fixture", MaxRows)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
