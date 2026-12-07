// Package review connects the desktop to the PA runner using only an injected
// local provider and a synthetic approval host. It exposes no apply operation.
package review

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/ViinaWang/agent-platform/internal/contract"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
	"github.com/ViinaWang/agent-platform/internal/pa/run"
)

const (
	Path   = "README.md"
	Before = "# Original demo README\n"
	After  = "# Proposed demo README\n"
)

type Phase string

const (
	Approved Phase = "Approved"
	Declined Phase = "Declined"
	Canceled Phase = "Canceled"
	Failed   Phase = "Failed"
)

// Snapshot contains copied immutable review values, not a filesystem handle.
type Snapshot struct {
	Path   string
	Before string
	After  string
	Digest string
}

type Update struct {
	Text     string
	Review   Snapshot
	Terminal Phase
}

type choice struct {
	digest string
	allow  bool
}

type Session struct {
	ctx      context.Context
	cancel   context.CancelFunc
	updates  chan Update
	choices  chan choice
	awaiting string // only the UI thread reads or writes this field

	// Only the worker writes terminal. The UI reads it only after updates
	// is closed, which synchronizes the write even after early cancellation.
	terminal Phase
}

func Fixture() run.ScriptedProvider {
	p := run.ScriptedProvider{}
	rows := []any{
		map[string]any{"seq": 1, "type": "delta", "text": "Reading the demo fixture. "},
		map[string]any{"seq": 2, "type": "delta", "text": "你好，世界。"},
		map[string]any{"seq": 3, "type": "proposal", "path": Path, "replacement": After},
		map[string]any{"seq": 4, "type": "delta", "text": strings.Repeat("sample ", 96) + "\nReview complete."},
		map[string]any{"seq": 5, "type": "stop"},
	}
	for _, row := range rows {
		b, err := json.Marshal(row)
		if err != nil {
			panic(err) // fixed local fixture uses only JSON string/int values
		}
		p.Fragments = append(p.Fragments, string(b)+"\n")
	}
	return p
}

// Start takes any in-process provider for tests; the app only passes Fixture.
// The worker never accesses a workspace, model service or desktop state.
func Start(parent context.Context, runID string, provider run.Provider) *Session {
	ctx, stop := context.WithCancel(parent)
	s := &Session{
		ctx:     ctx,
		cancel:  stop,
		updates: make(chan Update, 1),
		choices: make(chan choice, 1),
	}
	go s.execute(ctx, runID, provider)
	return s
}

// Poll never blocks the UI. The desktop discards the session after receiving
// Terminal; any later poll may still read that same terminal snapshot.
func (s *Session) Poll() (Update, bool) {
	select {
	case update, ok := <-s.updates:
		if !ok {
			return Update{Terminal: s.terminal}, true
		}
		if update.Review.Digest != "" && s.ctx.Err() == nil {
			s.awaiting = update.Review.Digest
		}
		return update, true
	default:
		return Update{}, false
	}
}

func (s *Session) Cancel() { s.cancel() }

// Decide can consume only the exact snapshot delivered to the UI once.
// Call it and Poll from the same UI thread.
func (s *Session) Decide(digest string, allow bool) bool {
	if digest == "" || digest != s.awaiting {
		return false
	}
	select {
	case <-s.ctx.Done():
		return false
	default:
	}
	select {
	case s.choices <- choice{digest: digest, allow: allow}:
		s.awaiting = ""
		return true
	default:
		return false
	}
}

type host struct {
	runID    string
	s        *Session
	seen     bool // only runner calls Propose
	approved bool
}

func (h *host) Propose(ctx context.Context, p run.Proposal) (run.Decision, error) {
	if h.seen || p.RunID != h.runID || p.Frame != 3 || p.Path != Path || p.Replacement != After {
		return "", errors.New("proposal does not match the synthetic review")
	}
	h.seen = true
	id, err := policy.FrameID(p.RunID, p.Frame)
	if err != nil {
		return "", err
	}
	digest := policy.Binding("desktop-synthetic", id, p.Path, Before, p.Replacement)
	update := Update{Review: Snapshot{p.Path, Before, p.Replacement, digest}}
	if err := h.s.send(ctx, update); err != nil {
		return "", err
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case c := <-h.s.choices:
		if c.digest != digest {
			return "", errors.New("decision does not match this review")
		}
		if c.allow {
			h.approved = true
			return run.Approve, nil
		}
		return run.Reject, nil
	}
}

func (s *Session) send(ctx context.Context, event Update) error {
	select {
	case s.updates <- event:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Session) execute(ctx context.Context, id string, provider run.Provider) {
	defer close(s.updates)
	defer s.cancel()
	h := &host{runID: id, s: s}
	result, err := run.ExecuteProvider(ctx, id, provider, h, func(e contract.Event) error {
		// Once the host records a decision, terminal mapping below is the
		// sole source of the outcome. The synthetic stream preview is
		// continued only for an explicit approval: the underlying runner
		// may still emit neutral deltas after a rejection.
		if e.Kind == contract.Delta && (!h.seen || h.approved) {
			return s.send(ctx, Update{Text: e.Text})
		}
		return nil
	})
	switch {
	case result.Phase == run.Cancelled || (ctx.Err() != nil && errors.Is(err, ctx.Err())):
		s.terminal = Canceled
	case err == nil && result.Phase == run.Finished && result.LastDecision == run.Approve:
		s.terminal = Approved
	case err == nil && result.Phase == run.Finished && result.LastDecision == run.Reject:
		s.terminal = Declined
	default:
		s.terminal = Failed
	}
}
