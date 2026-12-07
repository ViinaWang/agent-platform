package main

import (
	"errors"

	"github.com/ViinaWang/agent-platform/internal/pa/home"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionmodel"
	"github.com/egoist/mygo/ui"
)

var _ homeViewDriver = (*desktop)(nil)

func (d *desktop) homeSnapshot() homeViewState {
	s := d.home.nav.Snapshot()
	return homeViewState{
		Route: homeViewRoute(s.Route), Generation: uint64(s.Generation), Active: homeViewAccess(s.Active),
		Cancelling: s.Cancelling, HasSession: d.homeCanOfferProvider(s) || (s.Route == home.Provider && s.SessionScope && s.Session.ID != ""),
		ProviderConfigured: s.Route == home.Provider && d.sessionSend != nil,
		LinkedReview: s.Review == home.LinkedReview, Closed: s.Closed, Notice: d.home.notice, RecoveryText: d.home.recovery,
	}
}

func (d *desktop) homeNavigate(at uint64, to homeViewRoute, discard bool) error {
	err := d.navigateHome(home.Generation(at), home.Route(to), discard)
	if errors.Is(err, home.ErrDiscard) {
		return errHomeViewDiscard
	}
	return err
}

func (d *desktop) homeCancel(at uint64) error { return d.home.cancel(home.Generation(at)) }

func (d *desktop) homeConfigureProvider(at uint64, in homeProviderInput) error {
	return d.configureHomeProvider(home.Generation(at), ProviderSetup{
		Target: sessionmodel.Target{Endpoint: in.Endpoint, Model: in.Model,
			MaxCompletionTokens: in.MaxCompletionTokens},
		TokenEnv: in.TokenEnvName,
	})
}

func (d *desktop) homeRenderChild(c *ui.Context) { d.renderHomeChild(c) }
