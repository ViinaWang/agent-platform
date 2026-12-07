package main

import (
	"context"
	"sync"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/workbench"
	"github.com/ViinaWang/agent-platform/internal/pa/filereview"
	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
)

const (
	wbrFixtureOK = "--workbench-review-fixture"
	wbrFixtureStaleEvidence = "--workbench-review-stale-evidence-fixture"
	wbrFixtureStaleTarget = "--workbench-review-stale-target-fixture"
	wbrFixtureTarget = "docs/review-target.md"
	wbrFixtureBefore = "# Fixture target\nOriginal simulated bytes.\n"
)

func isWorkbenchReviewFixture(flag string) bool {
	return flag == wbrFixtureOK || flag == wbrFixtureStaleEvidence || flag == wbrFixtureStaleTarget
}

type fixtureWorkbenchReview struct {
	scenario string
	mu sync.Mutex
	last *fixtureWorkbenchLink
}

func (f *fixtureWorkbenchReview) Attach(ctx context.Context, scope workbench.Scope, seen workbench.Evidence) (workbenchReviewLink, error) {
	want, err := (workbench.Fixture{}).Capture(ctx, scope, workbench.Selection{
		Path: seen.Path, StartLine: seen.StartLine, EndLine: seen.EndLine, ExpectedDigest: seen.SourceDigest,
	})
	if err != nil {
		return nil, errWBREvidenceUnavailable
	}
	if want != seen {
		return nil, errWBREvidenceStale
	}
	p := &fixtureWorkbenchLink{scenario: f.scenario, current: wbrFixtureBefore,
		binding: policy.Binding(scope.ID, seen.SourceDigest, seen.Path, "", "")}
	f.mu.Lock()
	f.last = p
	f.mu.Unlock()
	return p, nil
}

type fixtureWorkbenchLink struct {
	mu sync.Mutex
	scenario, current, binding string
	target workbenchReviewTarget
	userRunID string
	ref filereview.Reference
	verdict journal.State
	writes int
}

func (f *fixtureWorkbenchLink) Preview(ctx context.Context, target workbenchReviewTarget, userRunID, draft string) (filereview.Reply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return filereview.Reply{}, err
	}
	if f.ref.Stamp != "" || target.Path != wbrFixtureTarget || target.State == "" || userRunID == "" ||
		(target.Backend != "files" && target.Backend != "sqlite") {
		return filereview.Reply{}, filereview.ErrRequest
	}
	runID := "mock-linked-" + userRunID
	id, err := policy.FrameID(runID, filereview.Frame)
	if err != nil {
		return filereview.Reply{}, err
	}
	f.userRunID, f.target = userRunID, target
	f.target.Initialize = false
	f.ref = filereview.Reference{
		RunID: runID, Frame: filereview.Frame, ID: id, Path: target.Path, Version: policy.Digest(f.current),
		ReplacementVersion: policy.Digest(draft), Stamp: f.binding,
	}
	f.verdict = journal.Pending
	before, after, ref := f.current, draft, f.ref
	return filereview.Reply{RunID: runID, State: journal.Pending, Before: &before, After: &after, Reference: &ref}, nil
}

func (f *fixtureWorkbenchLink) valid(t workbenchReviewTarget, runID string, ref filereview.Reference, draft string) bool {
	return f.ref.Stamp != "" && f.target == t && f.userRunID == runID && f.ref == ref &&
		policy.Digest(draft) == ref.ReplacementVersion && policy.Digest(f.current) == ref.Version
}

func (f *fixtureWorkbenchLink) Decide(ctx context.Context, target workbenchReviewTarget, userRunID string, ref filereview.Reference, draft string, approve bool) (filereview.Reply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return filereview.Reply{}, err
	}
	if !f.valid(target, userRunID, ref, draft) || f.verdict != journal.Pending {
		return filereview.Reply{}, filereview.ErrRefMismatch
	}
	if f.scenario == wbrFixtureStaleTarget {
		return filereview.Reply{}, filereview.ErrRefMismatch
	}
	f.verdict = journal.Rejected
	if approve {
		f.verdict = journal.Approved
	}
	return filereview.Reply{RunID: f.ref.RunID, State: f.verdict}, nil
}

func (f *fixtureWorkbenchLink) Apply(ctx context.Context, target workbenchReviewTarget, userRunID string, ref filereview.Reference, draft string) (filereview.Reply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return filereview.Reply{}, err
	}
	if !f.valid(target, userRunID, ref, draft) || f.verdict != journal.Approved {
		return filereview.Reply{}, filereview.ErrRefMismatch
	}
	if f.scenario == wbrFixtureStaleEvidence {
		return filereview.Reply{}, errWBREvidenceStale
	}
	f.current, f.verdict = draft, journal.Applied
	f.writes++
	return filereview.Reply{RunID: f.ref.RunID, State: f.verdict}, nil
}
