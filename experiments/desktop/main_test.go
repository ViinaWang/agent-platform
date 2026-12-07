package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestVisibleDecisions(t *testing.T) {
	for _, tc := range []struct{ button, want string }{
		{"Approve once", "Approved"}, {"Decline", "Declined"}, {"Cancel", "Canceled"},
	} {
		t.Run(tc.button, func(t *testing.T) {
			d := desktop{parent: t.Context()}
			defer d.cancel()
			v := ui.NewTester(d.view, 640, 480)
			click := func(label string) {
				t.Helper()
				if err := v.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			wait := func(label string) {
				t.Helper()
				deadline, stop := context.WithTimeout(t.Context(), 2*time.Second)
				defer stop()
				tick := time.NewTicker(time.Millisecond)
				defer tick.Stop()
				for !v.HasText(label) {
					select {
					case <-deadline.Done():
						t.Fatalf("want %q; got %q", label, v.Texts())
					case <-tick.C:
						v.Frame()
					}
				}
			}
			click("Start review")
			wait("Approval needed")
			if !v.HasText("Before: "+literal("# Original demo README\n")) ||
				!v.HasText("After: "+literal("# Proposed demo README\n")) {
				t.Fatalf("missing review: %q", v.Texts())
			}
			click(tc.button)
			wait(tc.want)
			if v.HasText("Preview limit: last 512 characters") != (tc.want == "Approved") {
				t.Fatalf("unexpected preview state: %q", v.Texts())
			}
			if v.HasText("Approve once") || !v.HasText("Synthetic review only. No files are changed.") {
				t.Fatalf("misleading terminal state: %q", v.Texts())
			}
		})
	}
}

func TestLiteralEscapesControlAndBidi(t *testing.T) {
	got := literal("hello\n\u202egniht\u009b界")
	for _, raw := range []string{"\n", "\u202e", "\u009b"} {
		if strings.Contains(got, raw) {
			t.Fatal("renderable review contains an unescaped control character")
		}
	}
	for _, want := range []string{`\n`, `\u202e`, `\u009b`, "界"} {
		if !strings.Contains(got, want) {
			t.Fatalf("want literal %q; got %q", want, got)
		}
	}
}
