package main

import (
	"strings"
	"testing"
	"time"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sendreview"
	"github.com/egoist/mygo/ui"
)

func setupSendFixture(t *testing.T, scenario string) (*ui.Tester, func(string), func(string)) {
	t.Helper()
	d := desktop{parent: t.Context(), sessionSend: &sessionSendPanel{
		source: sendreview.NewFixture(scenario), route: sendreview.FixtureRoute(),
	}}
	v := ui.NewTester(d.view, 780, 720)
	wait := func(text string) {
		t.Helper()
		for until := time.Now().Add(4 * time.Second); time.Now().Before(until); {
			v.Frame()
			if v.HasText(text) {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("missing %q in %q", text, v.Texts())
	}
	click := func(text string) {
		t.Helper()
		if err := v.Click(text); err != nil {
			t.Fatal(err)
		}
	}
	wait("Choose Research fixture")
	click("Choose Research fixture")
	return v, click, wait
}

func TestSendControlsShowExactReviewThenSeparateCommit(t *testing.T) {
	v, click, wait := setupSendFixture(t, sendreview.FixtureNormal)
	click("First saved revision")
	v.Type("1")
	click("Last saved revision")
	v.Type("2")
	click("New user prompt")
	v.Type("Prompt for the second round. 你好。")
	click("Preview exact send")
	wait("Exact send preview ready")
	for _, label := range []string{
		"Trusted endpoint: https://fixture.invalid/v1/chat/completions",
		"Trusted model: offline-fixture (256 output tokens max)",
		"Saved revision 1 · user: "+literal("Research question. 你好。"),
		"Saved revision 2 · assistant: "+literal("Second committed answer. 已保存。"),
		"New user prompt: "+literal("Prompt for the second round. 你好。"),
	} {
		wait(label)
	}
	if v.HasText("Commit completed turn") || v.HasText("Completed answer. Not saved.") {
		t.Fatal("preview automatically sent or exposed commit")
	}
	click("Confirm this send")
	wait("Completed answer. Not saved.")
	wait("Completed assistant answer: "+literal("Offline fixture answer. 这只是本地模拟。"))
	click("Commit completed turn")
	wait("Saved in this fixture session at revision 3.")
	if v.HasText("Confirm this send") || v.HasText("Commit completed turn") {
		t.Fatal("terminal actions could be replayed")
	}
	click("Return to fixture sessions")
	wait("Choose Research fixture")
	click("Choose Research fixture")
	wait("Selected Research fixture · saved revision 3")
}

func TestCancelLeavesExactDraftButNoSavedTurn(t *testing.T) {
	v, click, wait := setupSendFixture(t, sendreview.FixtureWaitForCancel)
	click("Send without saved history")
	click("New user prompt")
	v.Type("Keep this exact prompt")
	click("Preview exact send")
	wait("No saved history selected.")
	click("Confirm this send")
	wait("Streaming fixture reply. Not saved.")
	wait("Unsaved stream: "+literal("Offline fixture answer. "))
	click("Cancel send")
	wait("Cancelled. No turn saved.")
	wait("New user prompt: "+literal("Keep this exact prompt"))
	for _, text := range v.Texts() {
		if strings.Contains(text, "completed turn") || strings.Contains(text, "Unsaved stream") {
			t.Fatalf("cancelled stream left commit or stream text: %q", text)
		}
	}
}
