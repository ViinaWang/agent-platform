package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/workbench"
	"github.com/ViinaWang/agent-platform/internal/pa/filereview"
	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/egoist/mygo/ui"
)

const wbrTestDraft = "# Human draft\n分别审批。\n"

func reviewFixtureEvidence(t *testing.T) (workbench.Scope, workbench.Evidence) {
	t.Helper()
	fixture := workbench.Fixture{}
	scope, err := fixture.OpenRoot(t.Context(), workbench.FixtureRoot())
	if err != nil {
		t.Fatal(err)
	}
	e, err := fixture.Capture(t.Context(), scope, workbench.Selection{Path: "docs/guide.md", StartLine: 3, EndLine: 3})
	if err != nil {
		t.Fatal(err)
	}
	return scope, e
}

func nextReview(t *testing.T, p *workbenchReviewPanel) {
	t.Helper()
	for until := time.Now().Add(4 * time.Second); time.Now().Before(until); {
		p.poll()
		if p.pending == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("review request did not finish")
}

func fixtureTarget(t *testing.T, source *fixtureWorkbenchReview) (string, int) {
	t.Helper()
	source.mu.Lock()
	defer source.mu.Unlock()
	if source.last == nil {
		t.Fatal("fixture was not linked")
	}
	source.last.mu.Lock()
	defer source.last.mu.Unlock()
	return source.last.current, source.last.writes
}

func TestReviewStateDoesNotAuthorizeAnEarlyOrRepeatedApply(t *testing.T) {
	scope, evidence := reviewFixtureEvidence(t)
	source := &fixtureWorkbenchReview{scenario: wbrFixtureOK}
	p := workbenchReviewPanel{source: source, scope: scope, evidence: evidence, fixture: true,
		state: filepath.Join(t.TempDir(), "private"), target: wbrFixtureTarget, draft: wbrTestDraft}
	p.preview(t.Context())
	p.change(t.Context(), wbrApply)
	if p.pending != nil {
		t.Fatal("action enabled before attachment")
	}
	p.attach(t.Context())
	nextReview(t, &p)
	p.preview(t.Context())
	nextReview(t, &p)
	if p.status != wbrPreviewReady || p.ref.RunID == p.frozen.userRunID {
		t.Fatal("preview or linked identity is wrong")
	}
	p.change(t.Context(), wbrApply)
	if p.pending != nil {
		t.Fatal("apply enabled before approval")
	}
	p.draft = "New widget text must not become the approved draft"
	p.change(t.Context(), wbrApprove)
	first := p.pending
	p.change(t.Context(), wbrReject)
	if p.pending != first {
		t.Fatal("second decision dispatched during approval")
	}
	nextReview(t, &p)
	if body, writes := fixtureTarget(t, source); body != wbrFixtureBefore || writes != 0 || p.status != wbrApproved {
		t.Fatal("approval changed the target")
	}
	p.change(t.Context(), wbrApply)
	nextReview(t, &p)
	p.change(t.Context(), wbrApply)
	if body, writes := fixtureTarget(t, source); body != wbrTestDraft || writes != 1 || p.pending != nil || p.status != wbrFakeApplied {
		t.Fatal("apply did not consume the exact approved draft exactly once")
	}
}

func TestStaleEvidenceAndTargetAreDenied(t *testing.T) {
	for _, tc := range []struct{ scenario, want string }{
		{wbrFixtureStaleEvidence, wbrEvidenceStale}, {wbrFixtureStaleTarget, wbrTargetStale},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			scope, e := reviewFixtureEvidence(t)
			source := &fixtureWorkbenchReview{scenario: tc.scenario}
			p := workbenchReviewPanel{source: source, scope: scope, evidence: e, fixture: true,
				state: filepath.Join(t.TempDir(), "private"), target: wbrFixtureTarget, draft: wbrTestDraft}
			p.attach(t.Context())
			nextReview(t, &p)
			p.preview(t.Context())
			nextReview(t, &p)
			p.change(t.Context(), wbrApprove)
			nextReview(t, &p)
			p.change(t.Context(), wbrApply)
			nextReview(t, &p)
			p.change(t.Context(), wbrApply)
			if body, writes := fixtureTarget(t, source); body != wbrFixtureBefore || writes != 0 ||
				p.allowApply || p.pending != nil || p.status != tc.want {
				t.Fatalf("stale review not safely denied: %s", p.status)
			}
		})
	}
}

func TestNoFabricatedEvidenceOrUnexpectedApproval(t *testing.T) {
	scope, e := reviewFixtureEvidence(t)
	e.Excerpt = "different bytes"
	source := &fixtureWorkbenchReview{scenario: wbrFixtureOK}
	p := workbenchReviewPanel{source: source, scope: scope, evidence: e}
	p.attach(t.Context())
	nextReview(t, &p)
	if p.link != nil || p.status != wbrEvidenceStale {
		t.Fatal("modified evidence was attached")
	}
	p = workbenchReviewPanel{action: wbrApprove, showing: true, ref: filereview.Reference{RunID: "expected-linked-id"}}
	p.resolve(workbenchReviewReply{reply: filereview.Reply{RunID: "wrong-linked-id", State: journal.Approved}})
	if p.allowApply || !p.terminal {
		t.Fatal("wrong run's approval enabled apply")
	}
}

func TestWorkbenchReviewActualControls(t *testing.T) {
	source := &fixtureWorkbenchReview{scenario: wbrFixtureOK}
	d := desktop{parent: t.Context(), workbench: &workbenchPanel{
		source: workbench.Fixture{}, fixture: workbench.FixtureRoot(), reviewSource: source,
	}}
	v := ui.NewTester(d.view, 780, 720)
	click := func(label string) {
		t.Helper()
		if err := v.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(label string) {
		t.Helper()
		for until := time.Now().Add(4 * time.Second); time.Now().Before(until); {
			v.Frame()
			if v.HasText(label) {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("missing %q in %q", label, v.Texts())
	}
	click("Absolute workspace path")
	v.Type(workbench.FixtureRoot())
	click("Choose root")
	wait(workbench.Ready)
	click("Browse root")
	wait("Select first line: README.md")
	click("Select first line: README.md")
	wait("Review selected evidence")
	click("Review selected evidence")
	wait("Attach selected evidence")
	if v.HasText("Preview exact workbench change") {
		t.Fatal("opening a review silently attached evidence")
	}
	click("Attach selected evidence")
	wait(wbrAttached)
	click("Absolute review state")
	v.Type(filepath.Join(t.TempDir(), "private review"))
	click("Relative review target")
	v.Type(wbrFixtureTarget)
	click("Exact human draft")
	v.Type(wbrTestDraft)
	click("Preview exact workbench change")
	wait(wbrPreviewReady)
	wait("After: "+literal(wbrTestDraft))
	if v.HasText("Apply exact workbench draft") {
		t.Fatal("preview exposed Apply without approval")
	}
	click("Approve workbench draft")
	wait(wbrApproved)
	if body, writes := fixtureTarget(t, source); body != wbrFixtureBefore || writes != 0 {
		t.Fatal("approve control applied a draft")
	}
	click("Apply exact workbench draft")
	wait(wbrFakeApplied)
	if body, writes := fixtureTarget(t, source); body != wbrTestDraft || writes != 1 || v.HasText("Apply exact workbench draft") {
		t.Fatal("explicit Apply is not bound to the reviewed draft")
	}
}
