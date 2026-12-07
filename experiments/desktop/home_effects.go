package main

import (
	"context"
	"errors"
	"strings"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sendreview"
	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/workbench"
	"github.com/ViinaWang/agent-platform/internal/pa/home"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionmodel"
	"github.com/egoist/mygo/ui"
)

// homeRuntime belongs to the native UI loop. Workers hold only their exact
// context/lease and return one result; they do not mutate route or widgets.
type homeRuntime struct {
	nav      home.Navigator
	active   home.Lease
	owner    any // current panel identity; retired pointers may not dispatch
	notice   string
	recovery string
}

type homeLease = home.Lease
type homeAccess = home.Access
type homeGeneration = home.Generation

const (
	homeRead = home.Read
	homeSend = home.Send
	homeWrite = home.Write
)

func beginHomeAction(h *homeRuntime, owner any, at home.Generation, parent context.Context, access home.Access) (context.Context, homeLease, bool) {
	if h == nil {
		return parent, homeLease{}, parent.Err() == nil
	}
	if !h.owns(owner, at) {
		return parent, homeLease{}, false
	}
	lease, err := h.nav.Begin(parent, at, access)
	if err != nil {
		h.notice = "The selected action is no longer available."
		return parent, homeLease{}, false
	}
	h.active, h.notice, h.recovery = lease, "", ""
	return lease.Context(), lease, true
}

func (h *homeRuntime) owns(owner any, at home.Generation) bool {
	return h != nil && owner != nil && h.owner == owner && h.nav.Snapshot().Generation == at
}

func finishHomeAction(h *homeRuntime, l homeLease, uncertain bool) bool {
	if h == nil {
		return true
	}
	r := h.nav.Finish(l, uncertain)
	if r.Matched {
		h.active, h.recovery = homeLease{}, r.RecoveryText
	}
	return r.Matched && r.AcceptResult
}

func (h *homeRuntime) cancel(at home.Generation) error {
	s := h.nav.Snapshot()
	if s.Generation != at {
		return home.ErrExpired
	}
	if s.Active != home.Read && s.Active != home.Send {
		return home.ErrBusy
	}
	return h.nav.Cancel(h.active)
}

func (d *desktop) dirtyHome() bool {
	s := d.home.nav.Snapshot()
	switch s.Route {
	case home.Sessions:
		if d.history != nil && d.history.local != nil {
			l := d.history.local
			return l.input != "" || (l.source == nil && l.dir != "")
		}
	case home.Workspace:
		if d.workbench != nil {
			return d.workbench.root != "" && d.workbench.root != d.workbench.model.Scope.InputRoot
		}
	case home.Provider:
		return d.sessionSend != nil && d.sessionSend.prompt != "" && d.sessionSend.model.Phase != sendreview.Committed
	case home.Reviews:
		if s.Review == home.LinkedReview && d.workbench != nil && d.workbench.review != nil {
			p := d.workbench.review
			return !p.terminal && p.draft != ""
		}
	}
	return false
}

func (d *desktop) navigateHome(at home.Generation, route home.Route, discard bool) error {
	h := d.home
	if h == nil {
		return home.ErrScope
	}
	before := h.nav.Snapshot()
	if route == home.Provider && !d.homeCanOfferProvider(before) {
		return home.ErrScope
	}
	if err := h.nav.SetDirty(at, d.dirtyHome()); err != nil {
		return err
	}
	after, err := h.nav.Navigate(at, route, discard)
	if err != nil {
		return err
	}
	if before.Generation == after.Generation {
		return nil
	}
	h.notice, h.recovery, h.owner = "", "", nil
	if d.sessionSend != nil {
		if source, ok := d.sessionSend.source.(interface{ Discard() }); ok {
			source.Discard()
		}
		d.sessionSend = nil
	}
	oldSessions, oldWorkspace := d.history, d.workbench
	if !after.SessionScope {
		d.history = nil
	} else if oldSessions != nil && oldSessions.local != nil {
		oldSessions.local.input = ""
	}
	if !after.WorkspaceScope && oldWorkspace != nil {
		if source, ok := oldWorkspace.source.(*localWorkbenchSource); ok {
			source.Close()
		}
		d.workbench = nil
	}
	d.selected = nil
	switch after.Route {
	case home.Sessions:
		// On return create a fresh panel at the new epoch, rather than
		// reauthorizing callbacks from the previously rendered parent.
		fresh := &sessionPanel{home: h, homeAt: after.Generation, local: &localSessionPanel{}}
		if after.SessionScope && oldSessions != nil && oldSessions.local != nil {
			fresh.source = oldSessions.source
			fresh.local.dir, fresh.local.source = oldSessions.local.dir, oldSessions.local.source
		}
		d.history, h.owner = fresh, fresh
	case home.Workspace:
		fresh := &workbenchPanel{home: h, homeAt: after.Generation}
		if after.WorkspaceScope && oldWorkspace != nil {
			fresh.source, fresh.reviewSource = oldWorkspace.source, oldWorkspace.reviewSource
			fresh.root = oldWorkspace.model.Scope.InputRoot
			fresh.model = workbench.Model{Scope: oldWorkspace.model.Scope, Status: "Local workspace selected."}
		} else {
			source := &localWorkbenchSource{}
			fresh.source, fresh.reviewSource = source, source
		}
		d.workbench, h.owner = fresh, fresh
	case home.Reviews:
		fresh := &filePanel{home: h, homeAt: after.Generation, statusOnly: true}
		d.selected, h.owner = fresh, fresh
	}
	return nil
}

func (d *desktop) homeCanOfferProvider(s home.Snapshot) bool {
	return s.Route == home.Sessions && s.SessionScope && s.Session.ID != "" && d.history != nil &&
		d.home.owns(d.history, d.history.homeAt) && d.history.model.Loaded &&
		string(d.history.model.Selected.ID) == string(s.Session.ID)
}

func (d *desktop) configureHomeProvider(at home.Generation, setup ProviderSetup) error {
	if d.home == nil || d.history == nil || d.history.local == nil || d.history.local.source == nil || d.sessionSend != nil {
		return home.ErrScope
	}
	s := d.home.nav.Snapshot()
	if s.Generation != at {
		return home.ErrExpired
	}
	if s.Route != home.Provider || s.Active != home.Idle || !s.SessionScope || s.Session.ID == "" {
		return home.ErrScope
	}
	verified, err := ValidateProvider(setup)
	if err != nil {
		return err
	}
	return d.bindHomeProvider(s, verified, d.homeLookupEnv)
}

// The lookup function is passed as a value by the production mode hook.
// The provider only evaluates this name after explicit send consent.
func (d *desktop) bindHomeProvider(s home.Snapshot, verified ProviderSetup, lookup func(string) (string, bool)) error {
	target := verified.Target
	if verified.TokenEnv != "" && lookup == nil {
		return home.ErrScope
	}
	var credential sessionmodel.Credential
	if verified.TokenEnv != "" {
		name := verified.TokenEnv
		credential = func(ctx context.Context, approved sessionmodel.Target) (string, error) {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			if approved != target {
				return "", sessionmodel.ErrCredential
			}
			token, ok := lookup(name)
			if !ok || strings.TrimSpace(token) == "" {
				return "", sessionmodel.ErrCredential
			}
			return token, nil
		}
	}
	client := d.history.local.source.client
	host := sessionmodel.New(client, credential)
	route := sendreview.Route{Endpoint: target.Endpoint, Model: target.Model, MaxCompletionTokens: target.MaxCompletionTokens}
	p := &sessionSendPanel{home: d.home, homeAt: s.Generation,
		source: newBoundSessionSendSource(client, host, s.Session.ID, route), route: route, live: true}
	d.sessionSend, d.home.owner = p, p
	return nil
}

func (d *desktop) renderHomeChild(c *ui.Context) {
	s := d.home.nav.Snapshot()
	switch s.Route {
	case home.Sessions:
		if d.history != nil {
			d.sessionView(c)
		}
	case home.Workspace:
		if d.workbench != nil {
			d.workbenchView(c)
		}
	case home.Provider:
		if d.sessionSend != nil {
			d.sessionSendView(c)
		}
	case home.Reviews:
		if s.Review == home.LinkedReview && d.workbench != nil && d.workbench.review != nil {
			d.workbenchReviewView(c, d.workbench.review)
		} else if s.Review == home.StatusOnly && d.selected != nil {
			d.selectedView(c)
		}
	}
}

func (d *desktop) closeHome() {
	if d.home == nil {
		return
	}
	d.home.nav.Close()
	d.home.owner = nil
	// Window shutdown must not wait on an in-flight writer. Its existing
	// journal, not an app-level cancel, decides the recorded outcome.
	if d.workbench != nil {
		if source, ok := d.workbench.source.(*localWorkbenchSource); ok {
			go source.Close()
		}
	}
}

func isAmbiguousApply(applying bool, err error) bool {
	// The existing receipt layer makes a stronger distinction once it
	// receives a terminal state. Here err during Apply only advises lookup.
	return applying && err != nil && !errors.Is(err, context.Canceled)
}
