package main

import (
	"errors"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// This is a display boundary, not a capability. The app driver owns the
// actual navigator, leases, selected local scopes and host approvals.
type homeViewRoute uint8

const (
	viewHome homeViewRoute = iota
	viewSessions
	viewWorkspace
	viewProvider
	viewReviews
)

type homeViewAccess uint8

const (
	viewIdle homeViewAccess = iota
	viewRead
	viewSend
	viewWrite
)

type homeViewState struct {
	Route homeViewRoute
	Generation uint64
	Active homeViewAccess
	Cancelling bool
	HasSession bool
	ProviderConfigured bool
	LinkedReview bool
	Closed bool
	Notice string
	RecoveryText string
}

type homeProviderInput struct {
	Endpoint, Model string
	MaxCompletionTokens int
	TokenEnvName string // name only; never looked up by this view
}

var errHomeViewDiscard = errors.New("the current draft needs an explicit discard")

type homeViewDriver interface {
	homeSnapshot() homeViewState
	homeNavigate(at uint64, to homeViewRoute, discard bool) error
	homeCancel(at uint64) error
	homeConfigureProvider(at uint64, in homeProviderInput) error
	homeRenderChild(c *ui.Context)
}

type homeViewNavigation struct {
	at uint64
	from, to homeViewRoute
}

type homePanel struct {
	driver homeViewDriver
	lastRoute homeViewRoute
	lastGeneration uint64
	seen bool
	pendingNav *homeViewNavigation
	notice string
	endpoint, model, limit, tokenName string
}

func homeRouteName(r homeViewRoute) string {
	switch r {
	case viewSessions:
		return "Sessions"
	case viewWorkspace:
		return "Workspace"
	case viewProvider:
		return "Provider review"
	case viewReviews:
		return "Reviews"
	default:
		return "Home"
	}
}

func (p *homePanel) reconcile(s homeViewState) {
	if p.seen && p.lastGeneration == s.Generation && p.lastRoute == s.Route && !s.Closed {
		return
	}
	p.pendingNav = nil // an old dialog must not act on a newer selection
	p.notice, p.endpoint, p.model, p.limit, p.tokenName = "", "", "", "", ""
	p.seen, p.lastRoute, p.lastGeneration = true, s.Route, s.Generation
}

func (p *homePanel) navigate(c *ui.Context, s homeViewState, to homeViewRoute, discard bool) {
	if s.Closed || s.Active != viewIdle {
		return
	}
	if !discard && s.Route == viewProvider && !s.ProviderConfigured &&
		(p.endpoint != "" || p.model != "" || p.limit != "" || p.tokenName != "") {
		p.pendingNav = &homeViewNavigation{at: s.Generation, from: s.Route, to: to}
		c.Invalidate()
		return
	}
	err := p.driver.homeNavigate(s.Generation, to, discard)
	switch {
	case errors.Is(err, errHomeViewDiscard) && !discard:
		p.pendingNav = &homeViewNavigation{at: s.Generation, from: s.Route, to: to}
	case err != nil:
		p.pendingNav = nil
		p.notice = "Navigation is unavailable for this selection."
	default:
		p.pendingNav = nil
		p.notice, p.endpoint, p.model, p.limit, p.tokenName = "", "", "", "", ""
	}
	c.Invalidate()
}

func (p *homePanel) view(c *ui.Context) {
	s := p.driver.homeSnapshot()
	p.reconcile(s)
	ui.Column(c).Fill().Padding(14).Gap(8).Children(func() {
		ui.Text(c, "Personal Agent").FontSize(26).Bold()
		if s.Closed {
			ui.Text(c, "This window is closed.")
			return
		}
		if s.Route == viewHome {
			p.renderHome(c, s)
			return // offline Home never renders a state or provider panel
		}
		ui.Text(c, "Home / "+homeRouteName(s.Route)).Bold()
		if p.pendingNav != nil {
			p.renderDiscard(c, s)
			return
		}
		p.renderNavigation(c, s)
		if p.notice != "" {
			ui.Text(c, p.notice).Bold()
		}
		if s.Notice != "" {
			ui.Text(c, s.Notice)
		}
		if s.RecoveryText != "" {
			ui.Text(c, s.RecoveryText).Bold()
		}
		p.renderActive(c, s)
		if s.Route == viewReviews && !s.LinkedReview {
			ui.Text(c, "Review status only").Bold()
			ui.Text(c, "Approval and Apply require an explicitly linked review from Workspace.")
		}
		if s.Route == viewProvider && !s.ProviderConfigured {
			if s.HasSession {
				p.renderProviderSetup(c, s)
			} else {
				ui.Text(c, "Select a local session first.")
			}
			return
		}
		// In-flight children still render so a completed worker can be
		// observed by the driver. All effect authority stays in the driver.
		ui.Column(c).Grow(1).Children(func() { p.driver.homeRenderChild(c) })
	})
	if s.Active != viewIdle && !s.Closed {
		c.After(pollInterval)
	}
}

func (p *homePanel) renderHome(c *ui.Context, s homeViewState) {
	ui.Text(c, "Offline Home").FontSize(21).Bold()
	ui.Text(c, "Nothing is opened or sent from this screen.")
	if p.notice != "" {
		ui.Text(c, p.notice)
	}
	if s.RecoveryText != "" {
		ui.Text(c, s.RecoveryText).Bold()
	}
	for _, item := range []struct {
		route homeViewRoute
		detail string
	}{
		{viewSessions, "Open or initialize private local sessions, then choose a saved session."},
		{viewWorkspace, "Choose one local root to browse, search or select an excerpt."},
		{viewReviews, "Inspect a recorded review without approving or applying it."},
	} {
		ui.Column(c.Key(item.route)).Gap(3).Children(func() {
			if ui.Button(c, homeRouteName(item.route)).Clicked() {
				p.navigate(c, s, item.route, false)
			}
			ui.Text(c, item.detail)
		})
	}
}

func (p *homePanel) renderNavigation(c *ui.Context, s homeViewState) {
	ui.Row(c).Gap(8).Children(func() {
		for _, route := range []homeViewRoute{viewHome, viewSessions, viewWorkspace, viewReviews} {
			// An explicit Reviews click exits a linked review into the
			// status-only screen; the current ordinary route is inert.
			current := route == s.Route && !(route == viewReviews && s.LinkedReview)
			if ui.Button(c.Key(route), homeRouteName(route)).Disabled(current || s.Active != viewIdle).Clicked() {
				p.navigate(c, s, route, false)
			}
		}
		if s.Route == viewSessions && s.HasSession {
			if ui.Button(c.Key(viewProvider), "Provider review").Disabled(s.Active != viewIdle).Clicked() {
				p.navigate(c, s, viewProvider, false)
			}
		}
	})
}

func (p *homePanel) renderDiscard(c *ui.Context, s homeViewState) {
	nav := p.pendingNav
	if nav == nil || nav.at != s.Generation || nav.from != s.Route {
		return
	}
	ui.Text(c, "Discard the unsaved draft?").FontSize(20).Bold()
	ui.Text(c, "Discarding clears the local draft. It does not send, save, approve or apply it.")
	ui.Row(c).Gap(8).Children(func() {
		if ui.Button(c.Key("discard-draft"), "Discard draft and continue").Disabled(s.Active != viewIdle).Clicked() {
			p.navigate(c, s, nav.to, true)
		}
		if ui.Button(c.Key("keep-draft"), "Keep editing").Clicked() {
			p.pendingNav = nil
			c.Invalidate()
		}
	})
}

func (p *homePanel) renderActive(c *ui.Context, s homeViewState) {
	switch {
	case s.Cancelling:
		ui.Text(c, "Cancelling. Waiting for the current action to finish.").Bold()
	case s.Active == viewWrite:
		ui.Text(c, "Waiting for the confirmed local write result.").Bold()
	case s.Active == viewSend || s.Active == viewRead:
		if s.Active == viewSend {
			ui.Text(c, "Waiting for the confirmed send.").Bold()
		} else {
			ui.Text(c, "Reading selected local state.").Bold()
		}
		if ui.Button(c.Key("cancel-current"), "Cancel current action").Clicked() {
			if err := p.driver.homeCancel(s.Generation); err != nil {
				p.notice = "This action can no longer be cancelled."
			}
			c.Invalidate()
		}
	}
}

func (p *homePanel) renderProviderSetup(c *ui.Context, s homeViewState) {
	if s.Active != viewIdle {
		return
	}
	ui.Text(c, "Choose a trusted provider route").FontSize(20).Bold()
	ui.Text(c, "This setup does not connect. A later separate confirmation is required for each send.")
	ui.TextInput(c.Key("provider-endpoint"), &p.endpoint).Label("Trusted HTTPS endpoint").MaxLength(1024)
	ui.TextInput(c.Key("provider-model"), &p.model).Label("Provider model").MaxLength(128)
	ui.TextInput(c.Key("provider-limit"), &p.limit).Label("Maximum completion tokens").MaxLength(5)
	ui.TextInput(c.Key("provider-env-name"), &p.tokenName).Label("Token environment variable name (optional)").MaxLength(128)
	if ui.Button(c.Key("provider-open"), "Open provider setup").Clicked() {
		n, err := strconv.Atoi(strings.TrimSpace(p.limit))
		if err != nil || n < 1 || n > 2048 {
			p.notice = "Enter a completion limit from 1 to 2048."
			c.Invalidate()
			return
		}
		if err := p.driver.homeConfigureProvider(s.Generation, homeProviderInput{
			Endpoint: p.endpoint, Model: p.model, MaxCompletionTokens: n, TokenEnvName: p.tokenName,
		}); err != nil {
			p.notice = "Provider setup was not accepted. Check the exact HTTPS route and model."
		} else {
			p.notice, p.endpoint, p.model, p.limit, p.tokenName = "", "", "", "", ""
		}
		c.Invalidate()
	}
}
