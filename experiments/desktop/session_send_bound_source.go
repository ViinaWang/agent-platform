package main

import (
	"context"
	"errors"
	"sync"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sendreview"
	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/provider/openaichat"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionmodel"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionstore"
)

// The production client supplies only metadata for the single selected ID.
// The desktop never enumerates other local sessions to start a provider run.
type sessionSendDescriber interface {
	Describe(context.Context, contracts.SessionID) (contracts.Session, error)
}

type boundSendPlan struct {
	request sendreview.Request
	preview sessionmodel.Preview
	seal string
	sent bool
	completed sessionmodel.Completion
	operationID contracts.OperationID
	commitAttempted bool
}

// boundSessionSendSource retains opaque core capabilities only in this
// window. It adds no credential reads, network client, tool or workspace.
type boundSessionSendSource struct {
	mu sync.Mutex
	describer sessionSendDescriber
	host *sessionmodel.Host
	sid contracts.SessionID
	route sendreview.Route
	active *boundSendPlan
	busy bool
}

var _ sendreview.Source = (*boundSessionSendSource)(nil)

var errBoundSessionSend = errors.New("session or explicit provider action no longer matches")

func newBoundSessionSendSource(client sessionSendDescriber, host *sessionmodel.Host, sid contracts.SessionID, route sendreview.Route) *boundSessionSendSource {
	return &boundSessionSendSource{describer: client, host: host, sid: sid, route: route}
}

// Discard revokes the idle window's local capabilities without contacting
// either the provider or the store.
func (s *boundSessionSendSource) Discard() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.busy {
		s.active = nil
	}
}

func (s *boundSessionSendSource) List(ctx context.Context) ([]sendreview.Session, error) {
	if s.describer == nil || s.sid == "" {
		return nil, errBoundSessionSend
	}
	row, err := s.describer.Describe(ctx, s.sid)
	if err != nil {
		return nil, errBoundSessionSend
	}
	if row.ID != s.sid {
		return nil, errBoundSessionSend
	}
	return []sendreview.Session{{ID: string(row.ID), Title: "Local " + string(row.ID), Revision: uint64(row.Revision)}}, nil
}

func (s *boundSessionSendSource) Preview(ctx context.Context, r sendreview.Request) (sendreview.Preview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return sendreview.Preview{}, errBoundSessionSend
	}
	s.active = nil
	if s.host == nil || s.sid == "" || r.SessionID != string(s.sid) || r.Route != s.route {
		return sendreview.Preview{}, errBoundSessionSend
	}
	plan := sessionmodel.Plan{
		SessionID: s.sid, Expected: contracts.Revision(r.ExpectedRevision),
		History: sessionmodel.HistoryRange{First: contracts.Revision(r.First), Last: contracts.Revision(r.Last), NoHistory: r.NoHistory},
		Target: sessionmodel.Target{Endpoint: r.Route.Endpoint, Model: r.Route.Model, MaxCompletionTokens: r.Route.MaxCompletionTokens},
		UserText: r.UserText,
	}
	prepared, err := s.host.Prepare(ctx, plan)
	if errors.Is(err, sessionmodel.ErrStale) {
		return sendreview.Preview{}, sendreview.ErrStalePreview
	}
	if err != nil {
		return sendreview.Preview{}, err
	}
	view := prepared.View()
	if view.Plan != plan || view.Seal == "" {
		return sendreview.Preview{}, errBoundSessionSend
	}
	p := sendreview.Preview{Request: r, Seal: view.Seal, History: make([]sendreview.Message, 0, 2*len(view.Turns))}
	for _, turn := range view.Turns {
		p.History = append(p.History,
			sendreview.Message{Revision: uint64(turn.Revision), Role: "user", Text: turn.UserText},
			sendreview.Message{Revision: uint64(turn.Revision), Role: "assistant", Text: turn.AssistantText},
		)
	}
	// Apply the same desktop bounds to the exact projection before minting
	// a sendable local handle. The core independently enforces its limits.
	var m sendreview.Model
	if !m.BeginPreview(r, sendreview.Session{ID: r.SessionID, Revision: r.ExpectedRevision}, s.route) {
		return sendreview.Preview{}, errBoundSessionSend
	}
	m.LandPreview(p, nil)
	if m.Phase != sendreview.Ready {
		return sendreview.Preview{}, errBoundSessionSend
	}
	s.active = &boundSendPlan{request: r, preview: prepared, seal: view.Seal}
	return p, nil
}

func (s *boundSessionSendSource) Send(ctx context.Context, seal string, onDelta func(string) error) (sendreview.Answer, error) {
	s.mu.Lock()
	b := s.active
	if s.busy || b == nil || b.sent || seal == "" || seal != b.seal {
		s.mu.Unlock()
		return sendreview.Answer{Phase: sendreview.Failed, Seal: seal}, errBoundSessionSend
	}
	s.busy, b.sent = true, true
	s.mu.Unlock()

	result, err := s.host.Send(ctx, b.preview, sessionmodel.Consent{AllowSend: true, Seal: seal}, onDelta)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy = false
	a := sendreview.Answer{Phase: sendreview.Failed, Seal: seal}
	switch {
	case ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		a.Phase = sendreview.Cancelled
	case errors.Is(err, sessionmodel.ErrStale):
		a.Phase = sendreview.Stale
	case errors.Is(err, openaichat.ErrTransport), errors.Is(err, openaichat.ErrIncomplete):
		a.Phase = sendreview.Uncertain
	case err != nil:
	default:
		v := result.View()
		if v.SessionID != s.sid || uint64(v.Expected) != b.request.ExpectedRevision || v.OperationID == "" {
			a.Phase = sendreview.Uncertain
		} else {
			b.completed, b.operationID = result, v.OperationID
			a.Phase, a.Receipt, a.Text = sendreview.Complete, string(v.OperationID), v.AssistantText
		}
	}
	return a, nil
}

func (s *boundSessionSendSource) Commit(ctx context.Context, id string) (sendreview.CommitResult, error) {
	s.mu.Lock()
	b := s.active
	if s.busy || b == nil || b.commitAttempted || id == "" || id != string(b.operationID) {
		s.mu.Unlock()
		return sendreview.CommitResult{}, errBoundSessionSend
	}
	s.busy, b.commitAttempted = true, true
	s.mu.Unlock()

	row, err := s.host.Commit(ctx, b.completed, true)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy = false
	out := sendreview.CommitResult{Phase: sendreview.Uncertain,
		Seal: b.seal, Receipt: id, SessionID: b.request.SessionID}
	switch {
	case errors.Is(err, sessionmodel.ErrStale):
		out.Phase = sendreview.Stale
	case errors.Is(err, sessionstore.ErrCommitUnknown):
	case err != nil:
	case row.SessionID == s.sid && row.OperationID == b.operationID &&
		uint64(row.Revision) == b.request.ExpectedRevision+1 &&
		row.UserText == b.request.UserText && row.AssistantText == b.completed.View().AssistantText && row.ReviewReceiptRef == "":
		out.Phase, out.Revision = sendreview.Committed, uint64(row.Revision)
	}
	return out, nil
}
