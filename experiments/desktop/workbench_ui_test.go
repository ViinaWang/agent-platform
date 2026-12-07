package main

import (
	"testing"
	"time"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/workbench"
	"github.com/egoist/mygo/ui"
)

func workbenchTester(t *testing.T) (*ui.Tester, func(string), func(string)) {
	t.Helper()
	d := &desktop{parent: t.Context(), workbench: &workbenchPanel{source: workbench.Fixture{}, fixture: workbench.FixtureRoot()}}
	v := ui.NewTester(d.view, 780, 720)
	wait := func(label string) {
		t.Helper()
		for until := time.Now().Add(4 * time.Second); time.Now().Before(until); {
			v.Frame()
			if v.HasText(label) {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("missing %q in %q", label, v.Texts())
	}
	click := func(label string) {
		t.Helper()
		if err := v.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("Absolute workspace path")
	v.Type(workbench.FixtureRoot())
	click("Choose root")
	wait(workbench.Ready)
	return v, click, wait
}

func TestWorkbenchBrowseSearchAndExplicitEvidence(t *testing.T) {
	v, click, wait := workbenchTester(t)
	click("Browse root")
	wait("Open folder: docs")
	click("Open folder: docs")
	wait("Select first line: docs/guide.md")
	click("Search text")
	v.Type("alpha")
	click("Search root")
	wait("Select evidence: docs/guide.md:3")
	wait("Snippet truncated")
	wait("Results truncated. Narrow the search or browse a folder.")
	if v.HasText("Evidence selected locally") {
		t.Fatal("search auto-selected evidence")
	}
	click("Select evidence: docs/guide.md:3")
	wait("Selected evidence: docs/guide.md, lines 3-3")
	wait("Local selection only. Nothing attached or sent.")
	for _, action := range []string{"Approve", "Apply", "Attach", "Send to model"} {
		if v.HasText(action) {
			t.Fatalf("workbench exposed a privileged control: %s", action)
		}
	}
	click("Clear selected evidence")
	wait("Local evidence selection cleared")
}

func TestWorkbenchCancelsLoading(t *testing.T) {
	v, click, wait := workbenchTester(t)
	click("Search text")
	v.Type("loading-fixture")
	click("Search root")
	wait(workbench.Loading)
	click("Cancel request")
	wait(workbench.Canceled)
	if v.HasText("Evidence selected locally") || v.HasText("Cancel request") {
		t.Fatal("canceled search exposed an action")
	}
}
