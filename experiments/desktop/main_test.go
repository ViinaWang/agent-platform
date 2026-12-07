package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// Only interact through rendered controls and the toolkit frame clock. No
// sleeps, live model, GPU, or native window.
func TestVisibleDecisions(t *testing.T) {
	for _, tc := range []struct{ button, want string }{
		{"Allow once", "Completed"}, {"Decline", "Declined"}, {"Cancel", "Canceled"},
	} {
		t.Run(tc.button, func(t *testing.T) {
			d := desktop{}
			v := ui.NewTester(d.view, 640, 480)
			click := func(label string) {
				t.Helper()
				if err := v.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			click("Start demo")
			v.Advance(interval)
			v.Advance(interval)
			if !v.HasText("Approval needed") {
				t.Fatalf("no approval gate: %q", v.Texts())
			}
			click(tc.button)
			v.Advance(interval)
			v.Advance(interval)
			if v.HasText("Preview limit: last 512 characters") != (tc.want == "Completed") {
				t.Fatalf("unexpected preview state: %q", v.Texts())
			}
			if !v.HasText(tc.want) {
				t.Fatalf("want %s; got %q", tc.want, v.Texts())
			}
		})
	}
}
