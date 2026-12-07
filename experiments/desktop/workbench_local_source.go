package main

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/workbench"
	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/evidence"
)

var errWorkbenchScope = errors.New("workspace selection is no longer active")

// localWorkbenchSource keeps one actual scoped read pin. Root replacement,
// use, cancellation and close cannot make a former generation current again.
type localWorkbenchSource struct {
	mu     sync.Mutex
	root   *evidence.Host
	captured *evidence.Descriptor
	scope  workbench.Scope
	closed bool
}

var _ workbench.Source = (*localWorkbenchSource)(nil)

func (s *localWorkbenchSource) OpenRoot(ctx context.Context, input string) (workbench.Scope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return workbench.Scope{}, err
	}
	if s.closed {
		return workbench.Scope{}, errWorkbenchScope
	}
	// The user is selecting a new scope. Even a failed selection must not
	// implicitly leave readable data from the old root behind.
	s.reset()
	host, err := evidence.Open(ctx, input)
	if err != nil {
		return workbench.Scope{}, err
	}
	if err := ctx.Err(); err != nil {
		host.Close()
		return workbench.Scope{}, err
	}
	s.root = host
	s.scope = workbench.Scope{ID: rand.Text(), InputRoot: input, DisplayRoot: input}
	return s.scope, nil
}

func (s *localWorkbenchSource) reset() {
	if s.root != nil {
		s.root.Close()
	}
	s.root, s.scope, s.captured = nil, workbench.Scope{}, nil
}

func (s *localWorkbenchSource) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.reset()
}

// validate is called only while mu is held. Scope is an opaque generation,
// not a path; a request cannot open a different root.
func (s *localWorkbenchSource) validate(ctx context.Context, scope workbench.Scope) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed || s.root == nil || s.scope != scope {
		return errWorkbenchScope
	}
	return nil
}

func (s *localWorkbenchSource) Browse(ctx context.Context, scope workbench.Scope, dir string, limit int) (workbench.Page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.validate(ctx, scope); err != nil {
		return workbench.Page{}, err
	}
	if limit < 1 || limit > workbench.MaxRows {
		return workbench.Page{}, errWorkbenchScope
	}
	l, err := s.root.List(ctx, contracts.ListRequest{Path: dir, MaxEntries: limit})
	if err != nil {
		return workbench.Page{}, err
	}
	out := workbench.Page{ScopeID: scope.ID, Dir: dir, Truncated: l.Truncated}
	for _, item := range l.Entries {
		out.Rows = append(out.Rows, workbench.Row{Path: item.Path, Directory: item.Kind == "directory"})
	}
	return out, nil
}

func (s *localWorkbenchSource) Search(ctx context.Context, scope workbench.Scope, query string, limit int) (workbench.Page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.validate(ctx, scope); err != nil {
		return workbench.Page{}, err
	}
	if limit < 1 || limit > workbench.MaxRows {
		return workbench.Page{}, errWorkbenchScope
	}
	l, err := s.root.Search(ctx, contracts.SearchRequest{Path: ".", Query: query, MaxHits: limit})
	if err != nil {
		return workbench.Page{}, err
	}
	out := workbench.Page{ScopeID: scope.ID, Dir: ".", Query: query, Truncated: l.Truncated}
	for _, item := range l.Hits {
		out.Rows = append(out.Rows, workbench.Row{Path: item.Path, Line: item.Line.Number, Snippet: item.Line.Text})
	}
	return out, nil
}

func (s *localWorkbenchSource) Capture(ctx context.Context, scope workbench.Scope, pick workbench.Selection) (workbench.Evidence, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.validate(ctx, scope); err != nil {
		return workbench.Evidence{}, err
	}
	// A new explicit capture supersedes any earlier link, including if it fails.
	s.captured = nil
	d, err := s.root.Capture(ctx, evidence.Selection{
		Path: pick.Path, StartLine: pick.StartLine, EndLine: pick.EndLine, ExpectedDigest: pick.ExpectedDigest,
	})
	if err != nil {
		return workbench.Evidence{}, err
	}
	if err := ctx.Err(); err != nil {
		return workbench.Evidence{}, err
	}
	s.captured = &d
	return evidenceView(scope, d), nil
}
