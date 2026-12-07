package main

import (
	"context"
	"errors"
	"testing"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sendreview"
	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionmodel"
)

type localSendStoreProbe struct {
	sid contracts.SessionID
	revision contracts.Revision
	described []contracts.SessionID
	reads, writes int
}

func (p *localSendStoreProbe) Describe(_ context.Context, sid contracts.SessionID) (contracts.Session, error) {
	p.described = append(p.described, sid)
	return contracts.Session{ID: p.sid, Revision: p.revision}, nil
}

func (p *localSendStoreProbe) Read(_ context.Context, sid contracts.SessionID, after contracts.Revision, limit int) (contracts.TurnPage, error) {
	p.reads++
	page := contracts.TurnPage{Session: contracts.Session{ID: p.sid, Revision: p.revision}}
	if sid != p.sid || limit < 1 {
		return page, errors.New("mismatched test read")
	}
	for i := after + 1; i <= p.revision && len(page.Turns) < limit; i++ {
		page.Turns = append(page.Turns, contracts.Turn{SessionID: sid, Revision: i,
			UserText: "Exact saved question. 你好。", AssistantText: "Exact saved answer.",
			ReviewReceiptRef: "never an input attachment", OperationID: "never a provider operation"})
	}
	if len(page.Turns) > 0 && page.Turns[len(page.Turns)-1].Revision < p.revision {
		page.More, page.Next = true, page.Turns[len(page.Turns)-1].Revision
	}
	return page, nil
}

func (p *localSendStoreProbe) CommitText(context.Context, contracts.SessionID, contracts.Revision, contracts.OperationID, string, string) (contracts.Turn, error) {
	p.writes++
	return contracts.Turn{}, errors.New("unit fixture should never write")
}

func TestBoundSessionSourceNoLookupsOrWritesBeforeExactConsent(t *testing.T) {
	ctx := t.Context()
	store := &localSendStoreProbe{sid: "selected", revision: 1}
	route := sendreview.Route{Endpoint: "https://127.0.0.1:1/v1/chat/completions", Model: "fixture", MaxCompletionTokens: 41}
	var credentials int
	host := sessionmodel.New(store, func(_ context.Context, target sessionmodel.Target) (string, error) {
		credentials++
		if target.Endpoint != route.Endpoint || target.Model != route.Model || target.MaxCompletionTokens != route.MaxCompletionTokens {
			t.Fatal("credential lookup did not match the preview route")
		}
		// Deliberately stop here: no network action is attempted by this test.
		return "", sessionmodel.ErrCredential
	})
	source := newBoundSessionSendSource(store, host, store.sid, route)
	rows, err := source.List(ctx)
	if err != nil || len(rows) != 1 || rows[0].ID != string(store.sid) || len(store.described) != 1 ||
		store.described[0] != store.sid || store.reads != 0 || credentials != 0 {
		t.Fatal("opening the desktop mode did more than describe the selected session")
	}
	if _, err := source.Send(ctx, "before-preview", nil); err == nil {
		t.Fatal("send before a preview was accepted")
	}
	r := sendreview.Request{SessionID: string(store.sid), ExpectedRevision: 1, First: 1, Last: 1,
		UserText: "New human input. 精确预览。", Route: route}
	wrongSession := r
	wrongSession.SessionID = "another"
	if _, err := source.Preview(ctx, wrongSession); err == nil {
		t.Fatal("preview changed the bound session")
	}
	wrongRoute := r
	wrongRoute.Route.Endpoint = "https://127.0.0.1:2/v1/chat/completions"
	if _, err := source.Preview(ctx, wrongRoute); err == nil {
		t.Fatal("preview changed the trusted target")
	}
	p, err := source.Preview(ctx, r)
	if err != nil || p.Seal == "" || len(p.History) != 2 || p.Request != r ||
		p.History[0].Role != "user" || p.History[0].Text != "Exact saved question. 你好。" ||
		p.History[1].Role != "assistant" || p.History[1].Text != "Exact saved answer." || credentials != 0 {
		t.Fatal("preview did not provide the exact consented input")
	}
	if _, err := source.Send(ctx, p.Seal+"other", nil); err == nil || credentials != 0 {
		t.Fatal("unmatched confirmation started credential lookup")
	}
	if _, err := source.Commit(ctx, p.Seal); err == nil || store.writes != 0 {
		t.Fatal("a preview seal authorized local commit")
	}
	answer, err := source.Send(ctx, p.Seal, nil)
	if err != nil || answer.Phase != sendreview.Failed || answer.Receipt != "" || credentials != 1 {
		t.Fatal("credential failure was not a single explicit, noncommittable action")
	}
	if _, err := source.Send(ctx, p.Seal, nil); err == nil || credentials != 1 {
		t.Fatal("confirmed seal could be replayed")
	}
	if _, err := source.Commit(ctx, "arbitrary-op"); err == nil || store.writes != 0 {
		t.Fatal("failed send exposed a local write")
	}
}

func TestBoundSessionRejectsSupersededOrStalePreviewBeforeLookup(t *testing.T) {
	ctx := t.Context()
	store := &localSendStoreProbe{sid: "selected", revision: 1}
	route := sendreview.Route{Endpoint: "https://127.0.0.1:1/v1/chat/completions", Model: "fixture", MaxCompletionTokens: 41}
	h := sessionmodel.New(store, func(context.Context, sessionmodel.Target) (string, error) {
		t.Error("stale or superseded preview looked up a credential")
		return "", sessionmodel.ErrCredential
	})
	s := newBoundSessionSendSource(store, h, store.sid, route)
	r := sendreview.Request{SessionID: string(store.sid), ExpectedRevision: 1, NoHistory: true, UserText: "old", Route: route}
	p, err := s.Preview(ctx, r)
	if err != nil || len(p.History) != 0 {
		t.Fatalf("unexpected no-history result: %v", err)
	}
	r.UserText = "new preview"
	next, err := s.Preview(ctx, r)
	if err != nil || next.Seal == p.Seal {
		t.Fatalf("unexpected preview reseal: %v", err)
	}
	if _, err := s.Send(ctx, p.Seal, nil); err == nil {
		t.Fatal("older visible preview sent after replacement")
	}
	store.revision = 2
	a, err := s.Send(ctx, next.Seal, nil)
	if err != nil || a.Phase != sendreview.Stale || a.Receipt != "" {
		t.Fatalf("stale session was not refused: %v, %s", err, a.Phase)
	}
	if _, err := s.Preview(ctx, r); !errors.Is(err, sendreview.ErrStalePreview) || store.writes != 0 {
		t.Fatal("old local revision could still be previewed")
	}
}

func TestAnonymousBoundSessionRefusesMismatchedScopeAndRouteBeforePrepare(t *testing.T) {
	probe := &localSendStoreProbe{sid: "selected", revision: 1}
	route := sendreview.Route{Endpoint: "https://127.0.0.1:1/v1/chat/completions", Model: "fixture", MaxCompletionTokens: 41}
	source := newBoundSessionSendSource(probe, sessionmodel.New(probe, nil), probe.sid, route)
	base := sendreview.Request{SessionID: string(probe.sid), ExpectedRevision: 1, NoHistory: true,
		UserText: "Explicit human draft", Route: route}
	wrongSession := base
	wrongSession.SessionID = "different"
	wrongRoute := base
	wrongRoute.Route.Model = "different"
	for _, input := range []sendreview.Request{wrongSession, wrongRoute} {
		p, err := source.Preview(t.Context(), input)
		if err == nil || p.Seal != "" || probe.reads != 0 || probe.writes != 0 {
			t.Fatal("anonymous mismatched view reached core Prepare")
		}
	}
}

func TestAlreadyCancelledConsentCannotBeRetried(t *testing.T) {
	probe := &localSendStoreProbe{sid: "selected", revision: 1}
	route := sendreview.Route{Endpoint: "https://127.0.0.1:1/v1/chat/completions", Model: "fixture", MaxCompletionTokens: 41}
	host := sessionmodel.New(probe, func(context.Context, sessionmodel.Target) (string, error) {
		t.Fatal("cancelled consent reached the credential hook")
		return "", sessionmodel.ErrCredential
	})
	source := newBoundSessionSendSource(probe, host, probe.sid, route)
	p, err := source.Preview(t.Context(), sendreview.Request{SessionID: string(probe.sid), ExpectedRevision: 1,
		NoHistory: true, UserText: "Explicit human draft", Route: route})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if a, err := source.Send(ctx, p.Seal, nil); err != nil || a.Phase != sendreview.Cancelled || a.Receipt != "" {
		t.Fatal("cancelled consent did not stop without completion")
	}
	if _, err := source.Send(t.Context(), p.Seal, nil); err == nil || probe.writes != 0 {
		t.Fatal("same cancelled confirmation was reusable")
	}
}

func TestDiscardRevokesIdleDesktopPlan(t *testing.T) {
	probe := &localSendStoreProbe{sid: "selected", revision: 1}
	route := sendreview.Route{Endpoint: "https://127.0.0.1:1/v1/chat/completions", Model: "fixture", MaxCompletionTokens: 41}
	host := sessionmodel.New(probe, func(context.Context, sessionmodel.Target) (string, error) {
		t.Fatal("discarded preview reached the credential hook")
		return "", sessionmodel.ErrCredential
	})
	source := newBoundSessionSendSource(probe, host, probe.sid, route)
	p, err := source.Preview(t.Context(), sendreview.Request{SessionID: string(probe.sid), ExpectedRevision: 1,
		NoHistory: true, UserText: "Explicit draft then discarded", Route: route})
	if err != nil {
		t.Fatal(err)
	}
	before := probe.reads
	source.Discard()
	if _, err := source.Send(t.Context(), p.Seal, nil); err == nil || probe.reads != before || probe.writes != 0 {
		t.Fatal("discarded preview left a live capability")
	}
}
