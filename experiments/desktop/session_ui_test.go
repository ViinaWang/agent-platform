package main

import (
	"testing"
	"time"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sessionview"
	"github.com/egoist/mygo/ui"
)

func TestSessionUIOpenSwitchAndInterrupt(t *testing.T) {
	d := &desktop{parent: t.Context(), history: &sessionPanel{source: sessionview.Fixture{}}}
	v := ui.NewTester(d.view, 640, 700)
	wait := func(text string) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			v.Frame()
			if v.HasText(text) {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("never saw %q; texts: %q", text, v.Texts())
	}
	click := func(label string) {
		t.Helper()
		if err := v.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	wait("Open Research log")
	click("Open Research log")
	wait("Assistant: Saved research note. 这是已保存的内容。")
	wait("Read result · Read only: sample.txt (24 bytes)")
	wait("Recorded review reference (status only): fixture-receipt")
	click("Start mock preview")
	wait("Streaming preview · Not saved")
	click("Interrupt preview")
	wait("Interrupted preview · Not saved")
	for _, action := range []string{"Approve once", "Approve review", "Approve exact draft", "Apply to README", "Apply exact draft"} {
		if v.HasText(action) {
			t.Fatalf("read-only history rendered %q", action)
		}
	}
	click("Open Build notes")
	wait("Assistant: Saved build summary. 构建完成。")
	if v.HasText("Assistant: Saved research note. 这是已保存的内容。") || v.HasText("Interrupted preview · Not saved") {
		t.Fatal("switch leaked the old session")
	}
	click("Reopen saved turns")
	wait("Assistant: Saved build summary. 构建完成。")
	click("Open Research log")
	wait("Assistant: Saved research note. 这是已保存的内容。")
	if v.HasText("Interrupted preview · Not saved") {
		t.Fatal("interrupted preview was saved")
	}
}
