package home

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func goTo(t *testing.T, n *Navigator, want Route, discard bool) Snapshot {
	t.Helper()
	if s, err := n.Navigate(n.Snapshot().Generation, want, discard); err != nil || s.Route != want {
		t.Fatalf("navigate to %d: %+v (%v)", want, s, err)
	} else {
		return s
	}
}

func chooseLocalSession(t *testing.T, n *Navigator) Snapshot {
	t.Helper()
	s := goTo(t, n, Sessions, false)
	setup, err := n.ResetScope(s.Generation, false)
	if err != nil {
		t.Fatal(err)
	}
	s, err = n.BindSessions(setup.Generation)
	if err != nil {
		t.Fatal(err)
	}
	s, err = n.SelectSession(s.Generation, SessionRef{ID: "local-A", Revision: 2}, false)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestZeroHomeHasNoEffectsAndProviderRequiresAnExplicitSession(t *testing.T) {
	var n Navigator
	start := n.Snapshot()
	if start != (Snapshot{Version: Version, Route: Home}) || Version != 1 {
		t.Fatalf("zero value isn't offline Home: %+v", start)
	}
	for _, access := range []Access{Idle, Read, Send, Write} {
		if _, err := n.Begin(t.Context(), start.Generation, access); !errors.Is(err, ErrScope) {
			t.Fatalf("Home admitted %d: %v", access, err)
		}
	}
	if err := n.SetDirty(start.Generation, true); !errors.Is(err, ErrScope) {
		t.Fatalf("Home became a draft scope: %v", err)
	}
	if _, err := n.Navigate(start.Generation, Provider, false); !errors.Is(err, ErrScope) {
		t.Fatalf("provider opened directly from Home: %v", err)
	}
	landing := goTo(t, &n, Sessions, false)
	if landing.SessionScope || landing.Session.ID != "" {
		t.Fatalf("Sessions inferred a state path or selected row: %+v", landing)
	}
	if _, err := n.SelectSession(landing.Generation, SessionRef{ID: "not-opened"}, false); !errors.Is(err, ErrScope) {
		t.Fatalf("selected a session without opening private state: %v", err)
	}
	if _, err := n.Navigate(landing.Generation, Provider, false); !errors.Is(err, ErrScope) {
		t.Fatalf("provider opened without selected saved session: %v", err)
	}

	local := chooseLocalSession(t, &n)
	provider := goTo(t, &n, Provider, false)
	if provider.Session != local.Session || !provider.SessionScope || provider.WorkspaceScope ||
		provider.Generation == local.Generation || provider.Dirty {
		t.Fatalf("provider did not bind only the selected session: %+v", provider)
	}
	if _, err := n.Begin(t.Context(), local.Generation, Send); !errors.Is(err, ErrExpired) {
		t.Fatalf("old screen could start an action: %v", err)
	}
	back := goTo(t, &n, Sessions, false)
	if back.Session != local.Session || back.Generation == provider.Generation {
		t.Fatalf("return lost selected parent or kept provider generation: %+v", back)
	}
	home := goTo(t, &n, Home, false)
	if home.SessionScope || home.Session != (SessionRef{}) || home.WorkspaceScope || home.Review != NoReview {
		t.Fatalf("Home retained prior capabilities: %+v", home)
	}
}

func TestScopeReplacementAndDirtyDiscardInvalidateFormerSelections(t *testing.T) {
	var n Navigator
	old := chooseLocalSession(t, &n)
	if err := n.SetDirty(old.Generation, true); err != nil {
		t.Fatal(err)
	}
	want := SessionRef{ID: "local-B", Revision: 4}
	if _, err := n.SelectSession(old.Generation, want, false); !errors.Is(err, ErrDiscard) ||
		n.Snapshot().Session != old.Session || !n.Snapshot().Dirty {
		t.Fatalf("switch without discard changed original selection: %v", err)
	}
	if _, err := n.ResetScope(old.Generation, false); !errors.Is(err, ErrDiscard) {
		t.Fatalf("scope reset allowed silent draft loss: %v", err)
	}
	if _, err := n.Navigate(old.Generation, Workspace, false); !errors.Is(err, ErrDiscard) {
		t.Fatalf("route switch allowed silent draft loss: %v", err)
	}
	current, err := n.SelectSession(old.Generation, want, true)
	if err != nil || current.Session != want || current.Dirty || current.Generation == old.Generation {
		t.Fatalf("explicit discard did not replace the session: %+v (%v)", current, err)
	}
	if err := n.SetDirty(old.Generation, true); !errors.Is(err, ErrExpired) {
		t.Fatalf("old form modified the new selected session: %v", err)
	}
	reset, err := n.ResetScope(current.Generation, false)
	if err != nil || reset.SessionScope || reset.Session != (SessionRef{}) || reset.Generation == current.Generation {
		t.Fatalf("old scope installed before opening another path: %+v (%v)", reset, err)
	}
	if _, err := n.BindSessions(current.Generation); !errors.Is(err, ErrExpired) {
		t.Fatalf("late old state open reactivated a former scope: %v", err)
	}
	if _, err := n.Navigate(reset.Generation, Provider, false); !errors.Is(err, ErrScope) {
		t.Fatalf("missing new scope still retained provider path: %v", err)
	}
}

func TestStatusOnlyReviewCannotWriteButLinkedReviewKeepsItsExactParent(t *testing.T) {
	var n Navigator
	status := goTo(t, &n, Reviews, false)
	if status.Review != StatusOnly || status.WorkspaceScope {
		t.Fatalf("status view inferred write scope: %+v", status)
	}
	if _, err := n.Begin(t.Context(), status.Generation, Write); !errors.Is(err, ErrScope) {
		t.Fatalf("status-only review allowed a write operation: %v", err)
	}
	read, err := n.Begin(t.Context(), status.Generation, Read)
	if err != nil || !n.Finish(read, false).AcceptResult {
		t.Fatalf("status-only read unavailable: %v", err)
	}

	w := goTo(t, &n, Workspace, false)
	if _, err := n.OpenLinkedReview(w.Generation, false); !errors.Is(err, ErrScope) {
		t.Fatalf("unopened workspace allowed linked review: %v", err)
	}
	bound, err := n.BindWorkspace(w.Generation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.Begin(t.Context(), bound.Generation, Write); !errors.Is(err, ErrScope) {
		t.Fatalf("browsing view was made writable: %v", err)
	}
	review, err := n.OpenLinkedReview(bound.Generation, false)
	if err != nil || review.Review != LinkedReview || !review.WorkspaceScope ||
		review.Generation == bound.Generation || review.SessionScope {
		t.Fatalf("contextual review lost scope or generation guard: %+v (%v)", review, err)
	}
	if _, err := n.Begin(t.Context(), bound.Generation, Write); !errors.Is(err, ErrExpired) {
		t.Fatalf("old workspace could start review operation: %v", err)
	}
	back := goTo(t, &n, Workspace, false)
	if back.Review != NoReview || !back.WorkspaceScope || back.Generation == review.Generation {
		t.Fatalf("parent return did not safely drop review capabilities: %+v", back)
	}
	if _, err := n.Begin(t.Context(), back.Generation, Write); !errors.Is(err, ErrScope) {
		t.Fatalf("former review left its write gate on workspace: %v", err)
	}
	linked, err := n.OpenLinkedReview(back.Generation, false)
	if err != nil {
		t.Fatal(err)
	}
	readOnly := goTo(t, &n, Reviews, false)
	if readOnly.Review != StatusOnly || readOnly.WorkspaceScope || readOnly.Generation == linked.Generation {
		t.Fatalf("ordinary Reviews route inherited the directly linked write scope: %+v", readOnly)
	}
}

func TestCancelSendWaitsForMatchingFinishAndCannotReplay(t *testing.T) {
	var n Navigator
	chooseLocalSession(t, &n)
	screen := goTo(t, &n, Provider, false)
	l, err := n.Begin(t.Context(), screen.Generation, Send)
	if err != nil || l.Context() == nil || l.Generation() != screen.Generation {
		t.Fatalf("missing active send lease: %v", err)
	}
	if err := n.Cancel(l); err != nil || !n.Snapshot().Cancelling || !errors.Is(l.Context().Err(), context.Canceled) {
		t.Fatalf("cancel failed to signal actual selected request: %v", err)
	}
	if _, err := n.Navigate(screen.Generation, Home, true); !errors.Is(err, ErrBusy) {
		t.Fatalf("could navigate during cancel teardown: %v", err)
	}
	if _, err := n.Begin(t.Context(), screen.Generation, Send); !errors.Is(err, ErrBusy) {
		t.Fatalf("cancellation started a parallel/repeated send: %v", err)
	}
	got := n.Finish(l, false)
	if !got.Matched || got.AcceptResult || got.RecoveryText != CancelSendNotice || n.Snapshot().Active != Idle {
		t.Fatalf("late completed answer could land after cancellation: %+v", got)
	}
	goTo(t, &n, Home, false)
	if n.Finish(l, false).Matched || !errors.Is(n.Cancel(l), ErrExpired) {
		t.Fatal("old callback matched after scope exit")
	}
}

func TestWriterIsExclusiveUntilItsOutcomeCanBeReconciled(t *testing.T) {
	var n Navigator
	s := goTo(t, &n, Sessions, false)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const concurrent = 8
	results := make(chan struct {
		l Lease
		err error
	}, concurrent)
	var group sync.WaitGroup
	for i := 0; i < concurrent; i++ {
		group.Go(func() {
			l, err := n.Begin(ctx, s.Generation, Write)
			results <- struct { l Lease; err error }{l, err}
		})
	}
	group.Wait()
	close(results)
	var winning Lease
	count := 0
	for r := range results {
		if r.err == nil {
			winning = r.l
			count++
		} else if !errors.Is(r.err, ErrBusy) {
			t.Fatalf("unexpected writer result: %v", r.err)
		}
	}
	if count != 1 || n.Snapshot().Active != Write {
		t.Fatalf("writer mutex admitted %d", count)
	}
	if err := n.Cancel(winning); !errors.Is(err, ErrBusy) {
		t.Fatalf("attempted to cancel/replay a durable write as a pure read: %v", err)
	}
	cancel()
	if _, err := n.Navigate(s.Generation, Home, true); !errors.Is(err, ErrBusy) {
		t.Fatalf("cancelling a parent assumed a write was rolled back: %v", err)
	}
	f := n.Finish(winning, false)
	if !f.Matched || !f.AcceptResult || f.RecoveryText != UnconfirmedWrite || n.Snapshot().Active != Idle {
		t.Fatalf("actual write result could not be reconciled: %+v", f)
	}
	if n.Finish(winning, true).Matched {
		t.Fatal("writer result could be reused or applied twice")
	}
}

func TestCloseAndCrossWindowLeasesFailClosed(t *testing.T) {
	var a, b Navigator
	as := goTo(t, &a, Workspace, false)
	bs := goTo(t, &b, Workspace, false)
	old, err := a.Begin(t.Context(), as.Generation, Read)
	if err != nil {
		t.Fatal(err)
	}
	current, err := b.Begin(t.Context(), bs.Generation, Read)
	if err != nil {
		t.Fatal(err)
	}
	if b.Finish(old, false).Matched || !errors.Is(b.Cancel(old), ErrExpired) || b.Snapshot().Active != Read {
		t.Fatal("one window affected another window's operation")
	}
	a.Close()
	if !a.Snapshot().Closed || a.Snapshot().Route != Home || !errors.Is(old.Context().Err(), context.Canceled) ||
		a.Finish(old, false).Matched {
		t.Fatal("closing did not cancel and invalidate the old operation")
	}
	if _, err := a.Begin(t.Context(), a.Snapshot().Generation, Read); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed window accepted new action: %v", err)
	}
	if !b.Finish(current, false).AcceptResult {
		t.Fatal("other window could not finish normally")
	}
}
