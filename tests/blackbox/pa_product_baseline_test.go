package blackbox

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPAProductSQLiteTeamAcrossProcesses(t *testing.T) {
	const runID = "qa-sqlite-team"
	base := t.TempDir()
	w := workspaceFixture{workspace: filepath.Join(base, "demo 工作区"), state: filepath.Join(base, "private state")}
	w.readme = filepath.Join(w.workspace, "README.md")
	for _, dir := range []string{w.workspace, w.state} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	call := func(action, version string, wantExit int, wantState string) teamWorkspaceReply {
		t.Helper()
		args := []string{"-workspace-demo=" + action, "-workspace=" + w.workspace, "-state=" + w.state, "-state-backend=sqlite"}
		if action != "init" {
			args = append(args, "-run-id="+runID)
		}
		if action != "init" && action != "status" {
			args = append(args, "-team-draft")
		}
		if version != "" {
			args = append(args, "-expect-version="+version)
		}
		got := execute(t, "pa", args...)
		if got.code != wantExit || (wantExit == 0 && len(got.stderr) != 0) {
			t.Fatalf("%s: exit=%d want=%d stderr=%q stdout=%q", action, got.code, wantExit, got.stderr, got.stdout)
		}
		rows := lines[teamWorkspaceReply](t, got.stdout)
		if len(rows) != 1 || rows[0].State != wantState || (rows[0].Team != nil) != (action == "preview") {
			t.Fatalf("%s: unexpected response %s", action, got.stdout)
		}
		return rows[0]
	}

	call("init", "", 0, "initialized")
	workspaceBefore := workspaceFixtureSnapshot(t, w.workspace)
	p := call("preview", "", 0, "pending")
	wantTeam := expectedTeamReport("completed", 2, 2)
	if !reflect.DeepEqual(p.Team, &wantTeam) || p.Before != demoOriginal || p.After != demoReviewed ||
		p.Version != fixtureDigest(demoOriginal) || p.Path != "README.md" || p.RunID != runID || p.Frame != 2 {
		t.Fatalf("unexpected combined preview: %+v", p)
	}
	call("approve", fixtureDigest("not the reviewed version"), 3, "pending")
	call("apply", p.Version, 3, "pending")
	call("approve", p.Version, 0, "approved")
	approved := call("status", "", 0, "approved")
	if approved.CurrentVersion != p.Version || !reflect.DeepEqual(workspaceBefore, workspaceFixtureSnapshot(t, w.workspace)) {
		t.Fatal("review and approval must not modify the workspace")
	}

	wrong := execute(t, "pa", "-workspace-demo=apply", "-workspace="+w.workspace, "-state="+w.state,
		"-run-id="+runID, "-team-draft", "-expect-version="+p.Version)
	if wrong.code != 1 || len(wrong.stdout) != 0 || len(wrong.stderr) == 0 {
		t.Fatalf("SQLite approval unexpectedly reopened with the default file backend: %+v", wrong)
	}
	w.requireREADME(t, demoOriginal)

	call("apply", p.Version, 0, "applied")
	w.requireREADME(t, demoReviewed)
	first, err := os.Stat(w.readme)
	if err != nil {
		t.Fatal(err)
	}
	applied := call("status", "", 0, "applied")
	if applied.CurrentVersion != fixtureDigest(demoReviewed) {
		t.Fatalf("restarted status has wrong applied digest %q", applied.CurrentVersion)
	}
	call("apply", p.Version, 3, "applied")
	second, err := os.Stat(w.readme)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(first, second) || !first.ModTime().Equal(second.ModTime()) {
		t.Fatal("repeated SQLite-backed apply rewrote README")
	}
	w.requireREADME(t, demoReviewed)

	db, err := os.ReadFile(filepath.Join(w.state, "pa-state.sqlite3"))
	if err != nil || !bytes.HasPrefix(db, []byte("SQLite format 3\x00")) {
		t.Fatalf("missing actual SQLite database: %v", err)
	}
	for name := range workspaceFixtureSnapshot(t, w.state) {
		if strings.HasSuffix(name, ".decision") || strings.HasSuffix(name, ".intent") || strings.HasSuffix(name, ".outcome") {
			t.Fatalf("SQLite-backed state also recorded a file-journal transition: %s", name)
		}
	}
}
