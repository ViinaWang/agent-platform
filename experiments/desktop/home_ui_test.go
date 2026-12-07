package main

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"
)

type homeViewProbe struct {
	view homeViewState
	navigations []homeViewNavigation
	discards, cancels, children int
	dirty bool
	configured []homeProviderInput
}

func (p *homeViewProbe) homeSnapshot() homeViewState { return p.view }

func (p *homeViewProbe) homeNavigate(at uint64, to homeViewRoute, discard bool) error {
	p.navigations = append(p.navigations, homeViewNavigation{at: at, from: p.view.Route, to: to})
	if at != p.view.Generation || p.view.Active != viewIdle {
		return errors.New("private driver diagnostic")
	}
	if p.dirty && !discard {
		return errHomeViewDiscard
	}
	if discard {
		p.discards++
	}
	p.view.Route, p.view.Generation = to, p.view.Generation+1
	p.dirty = false
	return nil
}

func (p *homeViewProbe) homeCancel(at uint64) error {
	if at != p.view.Generation || (p.view.Active != viewRead && p.view.Active != viewSend) || p.view.Cancelling {
		return errors.New("cancel refused")
	}
	p.cancels++
	p.view.Cancelling = true
	return nil
}

func (p *homeViewProbe) homeConfigureProvider(at uint64, in homeProviderInput) error {
	if at != p.view.Generation || p.view.Route != viewProvider || !p.view.HasSession {
		return errors.New("provider configuration refused")
	}
	p.configured = append(p.configured, in)
	p.view.ProviderConfigured = true
	return nil
}

func (p *homeViewProbe) homeRenderChild(c *ui.Context) {
	p.children++
	if p.view.Route == viewReviews && !p.view.LinkedReview {
		ui.Text(c, "Recorded status projection")
	} else {
		ui.Text(c, "Selected local child")
	}
}

func clickHome(t *testing.T, v *ui.Tester, label string) {
	t.Helper()
	if err := v.Click(label); err != nil {
		t.Fatal(err)
	}
}

func TestHomeKeepsSetupAndAuthorityOffTheWelcomeScreen(t *testing.T) {
	probe := &homeViewProbe{}
	p := &homePanel{driver: probe}
	v := ui.NewTester(p.view, 780, 740)
	if !v.HasText("Offline Home") || probe.children != 0 || len(probe.navigations) != 0 || v.HasText("Provider review") {
		t.Fatal("Home implicitly opened a child or exposed a provider route")
	}
	clickHome(t, v, "Sessions")
	if !v.HasText("Home / Sessions") || v.HasText("Provider review") || probe.children == 0 {
		t.Fatal("unselected Sessions exposed provider navigation")
	}
	probe.view.HasSession = true
	v.Frame()
	clickHome(t, v, "Provider review")
	if !v.HasText("Choose a trusted provider route") || v.HasText("Confirm this send") {
		t.Fatal("provider setup implicitly sent")
	}
	clickHome(t, v, "Trusted HTTPS endpoint")
	v.Type("https://offline-fixture.invalid/v1/chat/completions")
	clickHome(t, v, "Provider model")
	v.Type("home-fixture")
	clickHome(t, v, "Maximum completion tokens")
	v.Type("64")
	clickHome(t, v, "Token environment variable name (optional)")
	v.Type("ONLY_AN_ENV_NAME")
	clickHome(t, v, "Open provider setup")
	if len(probe.configured) != 1 || probe.configured[0].Endpoint != "https://offline-fixture.invalid/v1/chat/completions" ||
		probe.configured[0].TokenEnvName != "ONLY_AN_ENV_NAME" || probe.configured[0].MaxCompletionTokens != 64 ||
		p.tokenName != "" || p.endpoint != "" || !v.HasText("Selected local child") {
		t.Fatal("explicit provider setup did not keep the exact scoped input")
	}
	clickHome(t, v, "Reviews")
	if !v.HasText("Review status only") || !v.HasText("Recorded status projection") || v.HasText("Selected local child") {
		t.Fatal("ordinary Review route did not stay status-only")
	}
}

func TestHomeDiscardRequiresExactCurrentConfirmation(t *testing.T) {
	probe := &homeViewProbe{view: homeViewState{Route: viewSessions, Generation: 3}, dirty: true}
	p := &homePanel{driver: probe}
	v := ui.NewTester(p.view, 780, 740)
	clickHome(t, v, "Home")
	if !v.HasText("Discard the unsaved draft?") || probe.discards != 0 || probe.view.Route != viewSessions {
		t.Fatal("navigation discarded the draft without consent")
	}
	clickHome(t, v, "Keep editing")
	if !v.HasText("Selected local child") || !probe.dirty {
		t.Fatal("Keep editing lost the child draft")
	}
	clickHome(t, v, "Reviews")
	probe.view.Generation++ // a trusted host reload invalidated the old modal
	v.Frame()
	if v.HasText("Discard draft and continue") || probe.discards != 0 {
		t.Fatal("old discard prompt survived a new generation")
	}
	clickHome(t, v, "Home")
	clickHome(t, v, "Discard draft and continue")
	if probe.discards != 1 || probe.dirty || !v.HasText("Offline Home") {
		t.Fatal("explicit discard did not navigate the bound generation")
	}
}

func TestHomeCancelWaitsAndWritesExposeRecoveryNotCancel(t *testing.T) {
	probe := &homeViewProbe{view: homeViewState{Route: viewWorkspace, Generation: 7, Active: viewRead}}
	p := &homePanel{driver: probe}
	v := ui.NewTester(p.view, 780, 740)
	if !v.HasText("Reading selected local state.") || !v.HasText("Selected local child") {
		t.Fatal("busy rendering hid worker completion paths")
	}
	clickHome(t, v, "Cancel current action")
	if probe.cancels != 1 || v.HasText("Cancel current action") || !v.HasText("Cancelling. Waiting for the current action to finish.") {
		t.Fatal("cancel allowed a second action or did not show waiting")
	}
	probe.view = homeViewState{Route: viewReviews, Generation: 8, LinkedReview: true, Active: viewWrite}
	v.Frame()
	if v.HasText("Cancel current action") || !v.HasText("Waiting for the confirmed local write result.") ||
		v.HasText("Review status only") {
		t.Fatal("linked write was presented as cancellable or status-only")
	}
	probe.view.Active = viewIdle
	probe.view.RecoveryText = "Write result unconfirmed. Inspect operation before any retry."
	v.Frame()
	if !v.HasText(probe.view.RecoveryText) {
		t.Fatal("recovery guidance was not shown")
	}
}
