package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/team"
	"github.com/ViinaWang/agent-platform/internal/pa/workspacedemo"
)

func TestTreeCommandUsesExplicitAllowlist(t *testing.T) {
	testCases := []struct {
		args []string
		code int
		state team.State
	}{
		{[]string{"tree"}, 2, ""},
		{[]string{"tree", "-roles=copy,structure"}, 0, team.Completed},
		{[]string{"tree", "-roles=copy,structure", "-budget=1"}, 3, team.Denied},
		{[]string{"tree", "-roles=unrestricted"}, 3, team.Denied},
	}
	for _, tc := range testCases {
		var stdout, stderr bytes.Buffer
		if status := command(t.Context(), tc.args, &stdout, &stderr); status != tc.code {
			t.Fatalf("args=%v status=%d stderr=%s", tc.args, status, stderr.String())
		}
		if tc.state == "" {
			if stdout.Len() != 0 || stderr.Len() == 0 {
				t.Fatalf("bad usage response %q / %q", &stdout, &stderr)
			}
			continue
		}
		var report team.Report
		if err := json.Unmarshal(stdout.Bytes(), &report); err != nil || report.Parent.State != tc.state {
			t.Fatalf("args=%v report=%+v err=%v", tc.args, report, err)
		}
	}
}

func TestTeamDraftStillRequiresExistingHostApproval(t *testing.T) {
	const original = "# Demo README\n\nOriginal mock documentation.\n"
	dir, state := t.TempDir(), t.TempDir()
	call := func(want int, action string, extra ...string) workspacedemo.Reply {
		t.Helper()
		args := append([]string{"-workspace-demo=" + action, "-workspace=" + dir, "-state=" + state}, extra...)
		var stdout, stderr bytes.Buffer
		if status := command(t.Context(), args, &stdout, &stderr); status != want {
			t.Fatalf("%v: status=%d want=%d stderr=%q", args, status, want, stderr.String())
		}
		var reply workspacedemo.Reply
		if err := json.Unmarshal(stdout.Bytes(), &reply); err != nil {
			t.Fatalf("%v stdout=%q: %v", args, stdout.String(), err)
		}
		return reply
	}
	check := func(want string) {
		t.Helper()
		content, err := os.ReadFile(filepath.Join(dir, "README.md"))
		if err != nil || string(content) != want {
			t.Fatalf("README=%q want=%q err=%v", content, want, err)
		}
	}
	call(0, "init")
	scope := []string{"-run-id=review-team", "-team-draft"}
	preview := call(0, "preview", scope...)
	if preview.Team == nil || preview.Team.Draft == nil || preview.After == nil || *preview.After != preview.Team.Draft.Replacement {
		t.Fatalf("no exact aggregate draft in preview: %+v", preview)
	}
	scopedReview := append(scope, "-expect-version="+preview.Version)
	if got := call(3, "apply", scopedReview...); got.State != "pending" {
		t.Fatalf("unapproved state=%s", got.State)
	}
	check(original)
	call(0, "approve", scopedReview...)
	check(original)
	call(0, "apply", scopedReview...)
	check(team.Text)
}
