package main

import (
	"context"
	"errors"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/workbench"
	"github.com/ViinaWang/agent-platform/internal/pa/evidence"
	"github.com/ViinaWang/agent-platform/internal/pa/filereview"
	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	host "github.com/ViinaWang/agent-platform/internal/pa/workbench"
)

var _ workbenchReviewSource = (*localWorkbenchSource)(nil)

func evidenceView(scope workbench.Scope, descriptor evidence.Descriptor) workbench.Evidence {
	v := descriptor.View()
	return workbench.Evidence{ScopeID: scope.ID, Path: v.Path, StartLine: v.StartLine,
		EndLine: v.EndLine, SourceDigest: v.SourceDigest, Excerpt: v.Excerpt}
}

// Attach consumes no permissions. It matches all visible copied fields to a
// currently held opaque descriptor from this exact pinned root, then asks the
// trusted host to recheck the full source digest.
func (s *localWorkbenchSource) Attach(ctx context.Context, scope workbench.Scope, view workbench.Evidence) (workbenchReviewLink, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.validate(ctx, scope); err != nil {
		return nil, workbenchReviewError(err)
	}
	if s.captured == nil || evidenceView(s.scope, *s.captured) != view {
		return nil, errWBREvidenceUnavailable
	}
	bound, err := host.LinkReview(ctx, s.scope.InputRoot, s.root, *s.captured)
	if err != nil {
		return nil, workbenchReviewError(err)
	}
	return &localWorkbenchReviewLink{owner: s, scope: scope, descriptor: s.captured, bound: bound}, nil
}

type localWorkbenchReviewLink struct {
	owner *localWorkbenchSource
	scope workbench.Scope
	descriptor *evidence.Descriptor
	bound *host.EvidenceReview
}

func (l *localWorkbenchReviewLink) checkLocked(ctx context.Context) error {
	if err := l.owner.validate(ctx, l.scope); err != nil {
		return workbenchReviewError(err)
	}
	if l.descriptor != l.owner.captured {
		return errWBREvidenceUnavailable
	}
	return nil
}

func workbenchReviewError(err error) error {
	switch {
	case errors.Is(err, host.ErrEvidenceStale):
		return errors.Join(errWBREvidenceStale, err)
	case errors.Is(err, host.ErrEvidenceUnavailable), errors.Is(err, errWorkbenchScope):
		return errors.Join(errWBREvidenceUnavailable, err)
	case errors.Is(err, host.ErrReviewTarget), errors.Is(err, host.ErrReviewBinding):
		return errors.Join(filereview.ErrRefMismatch, err)
	default:
		return err
	}
}

func (l *localWorkbenchReviewLink) Preview(ctx context.Context, target workbenchReviewTarget, userRunID, draft string) (filereview.Reply, error) {
	l.owner.mu.Lock()
	defer l.owner.mu.Unlock()
	if err := l.checkLocked(ctx); err != nil {
		return filereview.Reply{}, err
	}
	r, err := l.bound.Preview(ctx, host.ReviewTarget(target), userRunID, draft)
	return r, workbenchReviewError(err)
}

func (l *localWorkbenchReviewLink) Decide(ctx context.Context, target workbenchReviewTarget, userRunID string, ref filereview.Reference, draft string, approve bool) (filereview.Reply, error) {
	l.owner.mu.Lock()
	defer l.owner.mu.Unlock()
	if err := l.checkLocked(ctx); err != nil {
		return filereview.Reply{}, err
	}
	r, err := l.bound.Decide(ctx, host.ReviewTarget(target), userRunID, ref, draft, approve)
	return r, workbenchReviewError(err)
}

func (l *localWorkbenchReviewLink) Apply(ctx context.Context, target workbenchReviewTarget, userRunID string, ref filereview.Reference, draft string) (filereview.Reply, error) {
	l.owner.mu.Lock()
	defer l.owner.mu.Unlock()
	if err := l.checkLocked(ctx); err != nil {
		return filereview.Reply{}, err
	}
	r, err := l.bound.Apply(ctx, host.ReviewTarget(target), userRunID, ref, draft)
	if r.State == journal.Applied && target.Path == l.descriptor.View().Path {
		// A separately approved action can replace its own source. Do not
		// let the old in-memory selection authorize a new review afterward.
		l.owner.captured = nil
	}
	return r, workbenchReviewError(err)
}
