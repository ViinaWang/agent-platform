package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
	host "github.com/ViinaWang/agent-platform/internal/pa/workspacedemo"
	"github.com/egoist/mygo/ui"
)

func newPair(t *testing.T, backend string) host.Location {
	t.Helper()
	root := t.TempDir()
	w, s := filepath.Join(root, "demo workspace 界"), filepath.Join(root, "private state")
	for _, dir := range []string{w, s} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	loc := host.Location{Dir: w, StateDir: s, Backend: backend}
	if _, err := host.Execute(t.Context(), loc, host.Request{Action: host.Init}); err != nil {
		t.Fatal(err)
	}
	return loc
}

func fileBytes(t *testing.T, loc host.Location) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(loc.Dir, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func putBytes(t *testing.T, loc host.Location, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(loc.Dir, "README.md"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func complete(t *testing.T, l *localReview) {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for l.pending != nil && time.Now().Before(until) {
		l.pump()
		time.Sleep(time.Millisecond)
	}
	if l.pending != nil {
		t.Fatal("local operation did not finish")
	}
}

func startLocal(t *testing.T, loc host.Location) *localReview {
	t.Helper()
	l := &localReview{dir: loc.Dir, stateDir: loc.StateDir, sqlite: loc.Backend == "sqlite"}
	l.open(t.Context(), false)
	complete(t, l)
	if l.status != localPreview || !l.preview || l.reply.Before == nil || l.reply.After == nil {
		t.Fatalf("no full preview: %s", l.status)
	}
	return l
}

func TestLocalApproveThenApply(t *testing.T) {
	for _, backend := range []string{"files", "sqlite"} {
		t.Run(backend, func(t *testing.T) {
			loc := newPair(t, backend)
			old := fileBytes(t, loc)
			l := startLocal(t, loc)
			l.change(t.Context(), host.Apply)
			if l.pending != nil {
				t.Fatal("unapproved apply enabled")
			}
			l.change(t.Context(), host.Approve)
			first := l.pending
			l.change(t.Context(), host.Reject)
			if l.pending != first {
				t.Fatal("duplicate decision dispatched")
			}
			complete(t, l)
			if l.status != localApproved || !l.mayApply || fileBytes(t, loc) != old {
				t.Fatal("approval was not separate from mutation")
			}
			l.change(t.Context(), host.Apply)
			first = l.pending
			l.change(t.Context(), host.Apply)
			if l.pending != first {
				t.Fatal("duplicate apply dispatched")
			}
			complete(t, l)
			if l.status != localApplied || l.mayApply || fileBytes(t, loc) != *l.reply.After {
				t.Fatal("wrong terminal outcome")
			}
			l.change(t.Context(), host.Apply)
			if l.pending != nil {
				t.Fatal("already completed apply dispatched again")
			}
			reopened := &localReview{dir: loc.Dir, stateDir: loc.StateDir, lookupID: l.reply.RunID, sqlite: loc.Backend == "sqlite"}
			reopened.open(t.Context(), true)
			complete(t, reopened)
			if reopened.status != localApplied || reopened.mayApply || reopened.preview {
				t.Fatalf("status read was not read-only: %s", reopened.status)
			}
		})
	}
}

func TestStaleAndRejectDoNotWrite(t *testing.T) {
	for _, stage := range []string{"reject", "before approval", "before apply"} {
		t.Run(stage, func(t *testing.T) {
			loc := newPair(t, "files")
			l := startLocal(t, loc)
			want := fileBytes(t, loc)
			if stage == "reject" {
				l.change(t.Context(), host.Reject)
				complete(t, l)
				if l.status != localRejected {
					t.Fatalf("got %s", l.status)
				}
			} else {
				if stage == "before apply" {
					l.change(t.Context(), host.Approve)
					complete(t, l)
				}
				want = "Edited outside the review\n"
				putBytes(t, loc, want)
				if stage == "before approval" {
					l.change(t.Context(), host.Approve)
				} else {
					l.change(t.Context(), host.Apply)
				}
				complete(t, l)
				if l.status != localStale {
					t.Fatalf("got %s", l.status)
				}
			}
			if fileBytes(t, loc) != want || l.mayApply {
				t.Fatal("stale or rejected review affected the README")
			}
		})
	}
}

func TestReopenUncertainNeverReplays(t *testing.T) {
	loc := newPair(t, "files")
	before := fileBytes(t, loc)
	l := startLocal(t, loc)
	l.change(t.Context(), host.Approve)
	complete(t, l)
	selected := l.selection.Location()
	j, err := journal.Open(selected.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	// Model a process interruption after durable intent, before the effect.
	bind := policy.Binding(selected.Dir, l.reply.ID, l.reply.Path, l.reply.Version, policy.Digest(*l.reply.After))
	if err := j.Begin(l.reply.ID, bind); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		defer func() {
			if fileBytes(t, loc) != before {
				t.Error("uncertain action was auto-replayed")
			}
		}()
		reopened := &localReview{dir: loc.Dir, stateDir: loc.StateDir, lookupID: l.reply.RunID}
		reopened.open(t.Context(), true)
		complete(t, reopened)
		reopened.change(t.Context(), host.Apply)
		if reopened.status != localUncertain || reopened.mayApply || reopened.pending != nil || reopened.preview {
			t.Fatalf("uncertain state exposed action: %s", reopened.status)
		}
	}
}

func TestLocationAndFullPreviewLimits(t *testing.T) {
	f, other := newPair(t, "files"), newPair(t, "files")
	for _, l := range []*localReview{
		{dir: "relative", stateDir: f.StateDir},
		{dir: f.Dir, stateDir: f.Dir},
		{dir: f.Dir, stateDir: other.StateDir},
		{dir: f.Dir, stateDir: f.StateDir, sqlite: true},
	} {
		l.open(t.Context(), false)
		complete(t, l)
		if l.status != localRefused || l.reply.RunID != "" {
			t.Fatalf("accepted an invalid pair: %s", l.status)
		}
	}
	putBytes(t, f, strings.Repeat("a", maxReviewBytes+1))
	l := &localReview{dir: f.Dir, stateDir: f.StateDir}
	l.open(t.Context(), false)
	complete(t, l)
	l.change(t.Context(), host.Approve)
	if l.status != localTooLarge || l.pending != nil || l.reply.Before != nil || l.mayApply {
		t.Fatal("oversized preview can be approved")
	}
}

func TestHeadlessWorkspaceControls(t *testing.T) {
	loc := newPair(t, "files")
	old := fileBytes(t, loc)
	d := desktop{parent: t.Context()}
	v := ui.NewTester(d.view, 640, 480)
	click := func(label string) {
		t.Helper()
		if err := v.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			v.Frame()
			if v.HasText(want) {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("want %q; got %q", want, v.Texts())
	}
	click("Workspace review")
	click("Workspace path")
	v.Type(loc.Dir)
	click("State path")
	v.Type(loc.StateDir)
	click("Preview README")
	wait("Preview ready")
	click("Approve review")
	wait(localApproved)
	if fileBytes(t, loc) != old {
		t.Fatal("approve button wrote a file")
	}
	click("Apply to README")
	wait(localApplied)
	if v.HasText("Apply to README") || fileBytes(t, loc) == old {
		t.Fatal("apply was absent or not one-shot")
	}
}
