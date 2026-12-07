package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Only interact through rendered controls. The synthetic clock and a scratch
// control click drive time; no sleep, live model, GPU, or native window.
func TestVisibleDecisions(t *testing.T) {
	for _, tc := range []struct{ button, want string }{
		{"Allow once", "Completed"}, {"Decline", "Declined"}, {"Cancel", "Canceled"},
	} {
		t.Run(tc.button, func(t *testing.T) {
			now := time.Unix(100, 0)
			d := desktop{now: func() time.Time { return now }}
			v := ui.NewTester(d.view, 640, 480)
			click := func(label string) {
				t.Helper()
				if err := v.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			step := func() {
				now = now.Add(interval)
				click("Scratch input")
			}
			click("Start demo")
			step()
			step()
			if !v.HasText("Approval needed") {
				t.Fatalf("no approval gate: %q", v.Texts())
			}
			click(tc.button)
			step()
			step()
			if !v.HasText(tc.want) {
				t.Fatalf("want %s; got %q", tc.want, v.Texts())
			}
		})
	}
}
