package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	workbenchmodel "github.com/ViinaWang/agent-platform/experiments/desktop/internal/workbench"
	"github.com/ViinaWang/agent-platform/internal/pa/filereview"
	"github.com/ViinaWang/agent-platform/internal/pa/home"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionmodel"
)

func waitHomeEffect(t *testing.T, poll func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !poll() {
		select {
		case <-deadline:
			t.Fatal("local fixture action did not finish")
		case <-time.After(time.Millisecond):
		}
	}
}

func routeHomeFixture(t *testing.T, d *desktop, to home.Route, discard bool) {
	t.Helper()
	if err := d.navigateHome(d.home.nav.Snapshot().Generation, to, discard); err != nil {
		t.Fatalf("navigate to %v: %v", to, err)
	}
}

func TestHomeEffectsDefaultIsInertAndUsesExplicitSavedSession(t *testing.T) {
	var reads int
	d := desktop{parent: t.Context(), home: &homeRuntime{},
		homeLookupEnv: func(string) (string, bool) { reads++; return "", false }}
	defer d.closeHome()
	at := d.home.nav.Snapshot().Generation
	if d.history != nil || d.sessionSend != nil || d.workbench != nil || d.selected != nil {
		t.Fatal("idle Home launched a backend or inferred a path")
	}
	if err := d.navigateHome(at, home.Provider, true); !errors.Is(err, home.ErrScope) || reads != 0 {
		t.Fatalf("provider activated without a named local session: %v", err)
	}
	routeHomeFixture(t, &d, home.Sessions, false)
	s := d.history
	dir := filepath.Join(t.TempDir(), "private session state")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	checkEmpty := func() bool {
		x, err := os.ReadDir(dir)
		return err == nil && len(x) == 0
	}
	if s.source != nil || !checkEmpty() {
		t.Fatal("entering Sessions opened or initialized a directory")
	}
	s.local.dir = dir
	if err := d.navigateHome(d.home.nav.Snapshot().Generation, home.Home, false); !errors.Is(err, home.ErrDiscard) {
		t.Fatalf("typed setup form did not require explicit discard: %v", err)
	}
	// Keep editing, then explicitly submit the same setup form.
	s.connectLocal(t.Context(), true)
	if d.home.nav.Snapshot().Active != home.Write ||
		!errors.Is(d.navigateHome(d.home.nav.Snapshot().Generation, home.Home, true), home.ErrBusy) {
		t.Fatal("navigation could interrupt actual initialization")
	}
	waitHomeEffect(t, func() bool { s.pollLocal(t.Context()); return s.local.pending == nil })
	if s.local.source == nil || checkEmpty() || !d.home.nav.Snapshot().SessionScope {
		t.Fatalf("explicit initialization failed to bind local state: %q", s.local.status)
	}
	s.createLocal(t.Context())
	waitHomeEffect(t, func() bool {
		s.pollLocal(t.Context())
		s.poll()
		return s.local.pending == nil && s.pending == nil
	})
	entries := s.model.SessionList.Sessions
	if len(entries) != 1 {
		t.Fatalf("explicit create did not load one saved session: %v", entries)
	}
	s.load(t.Context(), entries[0].ID, 0)
	waitHomeEffect(t, func() bool { s.poll(); return s.pending == nil })
	s.local.input = "unsaved prompt"
	if err := d.navigateHome(d.home.nav.Snapshot().Generation, home.Provider, false); !errors.Is(err, home.ErrDiscard) ||
		s.local.input == "" || reads != 0 {
		t.Fatalf("automatic disclosure or silent discard: %v", err)
	}
	routeHomeFixture(t, &d, home.Provider, true)
	selected := d.home.nav.Snapshot()
	if selected.Session.ID == "" || d.history != s || s.local.input != "" || d.sessionSend != nil {
		t.Fatal("selected parent not retained or its drafts/route leaked")
	}
	target := sessionmodel.Target{Endpoint: "https://127.0.0.1:9/v1/chat/completions", Model: "fixture", MaxCompletionTokens: 10}
	if err := d.configureHomeProvider(selected.Generation, ProviderSetup{Target: target, TokenEnv: "UNREAD_FIXTURE_TOKEN"}); err != nil || reads != 0 {
		t.Fatalf("setup loaded a named credential or failed: %v", err)
	}
	bound, ok := d.sessionSend.source.(*boundSessionSendSource)
	if !ok || bound.sid != selected.Session.ID || bound.route.Endpoint != target.Endpoint || reads != 0 {
		t.Fatal("provider did not bind the exact existing session and selected target without lookup")
	}
	// The retained ancestor may not dispatch into its Provider child.
	s.createLocal(t.Context())
	if s.local.pending != nil || d.home.nav.Snapshot().Active != home.Idle {
		t.Fatal("retired parent dispatched into the provider epoch")
	}
	routeHomeFixture(t, &d, home.Sessions, false)
	if d.history == s || d.homeCanOfferProvider(d.home.nav.Snapshot()) {
		t.Fatal("return reused an old callback owner or inferred a renewed session selection")
	}
	s.createLocal(t.Context())
	if s.local.pending != nil || d.home.nav.Snapshot().Active != home.Idle {
		t.Fatal("retired parent reactivated on returning to Sessions")
	}
	routeHomeFixture(t, &d, home.Home, false)
	if d.history != nil || d.sessionSend != nil || d.home.nav.Snapshot().Session.ID != "" || reads != 0 {
		t.Fatal("returning Home retained live session capabilities")
	}
}

func TestHomeWorkbenchRequiresExplicitRootAndPlainReviewCannotStartPreview(t *testing.T) {
	d := desktop{parent: t.Context(), home: &homeRuntime{}}
	defer d.closeHome()
	routeHomeFixture(t, &d, home.Workspace, false)
	w := d.workbench
	dir := t.TempDir()
	if w.model.Scope.ID != "" || d.home.nav.Snapshot().WorkspaceScope {
		t.Fatal("workspace inferred its root")
	}
	w.root = dir
	req, permitted := w.model.BeginChoose(w.root)
	w.request(t.Context(), req, permitted)
	waitHomeEffect(t, func() bool { w.poll(); return w.pending == nil })
	if !d.home.nav.Snapshot().WorkspaceScope || w.model.Scope.ID == "" {
		t.Fatalf("explicit workspace did not bind: %v", w.model.Status)
	}
	s := d.home.nav.Snapshot()
	browse, permitted := w.model.BeginBrowse(".")
	if !permitted || browse.Action != workbenchmodel.Browse {
		t.Fatal("pinned workbench cannot start browsing")
	}
	// Passing to general Reviews cannot carry the scoped workspace.
	routeHomeFixture(t, &d, home.Reviews, false)
	if d.workbench != nil || d.selected == nil || !d.selected.statusOnly ||
		d.home.nav.Snapshot().Review != home.StatusOnly || d.home.nav.Snapshot().Generation == s.Generation {
		t.Fatal("plain review retained a workspace or write capability")
	}
	w.request(t.Context(), browse, true)
	if w.pending != nil || d.home.nav.Snapshot().Active != home.Idle {
		t.Fatal("a retired workspace callback could start a read in Reviews")
	}
	d.selected.begin(t.Context(), filereview.Selection{Create: true}, filereview.Request{Action: filereview.Preview})
	if d.selected.pending != nil || d.home.nav.Snapshot().Active != home.Idle {
		t.Fatal("status-only UI started an initialization/preview")
	}
}
