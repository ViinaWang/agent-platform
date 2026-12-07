package blackbox

import (
	"bytes"
	"os"
	"reflect"
	"testing"
)

type teamFixtureNode struct {
	ID       string `json:"id"`
	ParentID string `json:"parent_id"`
	Role     string `json:"role"`
	Depth    int    `json:"depth"`
	State    string `json:"state"`
	Finding  string `json:"finding"`
}

type teamFixtureDraft struct {
	Path        string `json:"path"`
	Replacement string `json:"replacement"`
}

type teamFixtureReport struct {
	Parent     teamFixtureNode   `json:"parent"`
	Children   []teamFixtureNode `json:"children"`
	MaxDepth   int               `json:"max_depth"`
	CountLimit int               `json:"count_limit"`
	WorkBudget int               `json:"work_budget"`
	Reserved   int               `json:"reserved"`
	Draft      *teamFixtureDraft `json:"draft"`
}

func expectedTeamReport(state string, count, budget int) teamFixtureReport {
	r := teamFixtureReport{
		Parent: teamFixtureNode{ID: "pa-review", State: state}, Children: []teamFixtureNode{},
		MaxDepth: 1, CountLimit: count, WorkBudget: budget,
	}
	if state == "denied" {
		return r
	}
	r.Children = append(r.Children, teamFixtureNode{"pa-review/structure", "pa-review", "structure", 1, "completed", "# Demo README"})
	r.Reserved = 1
	if state == "completed" {
		r.Children = append(r.Children, teamFixtureNode{"pa-review/copy", "pa-review", "copy", 1, "completed", "Reviewed mock update."})
		r.Draft = &teamFixtureDraft{"README.md", demoReviewed}
		r.Reserved = 2
	}
	return r
}

func checkTeamProcess(t *testing.T, got result, exit int, want teamFixtureReport) {
	t.Helper()
	if got.code != exit || (len(got.stderr) == 0) != (exit == 0) {
		t.Fatalf("team exit=%d want=%d stderr=%q stdout=%q", got.code, exit, got.stderr, got.stdout)
	}
	rows := lines[teamFixtureReport](t, got.stdout)
	if len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
		t.Fatalf("unexpected team JSON: %s; want %+v", got.stdout, want)
	}
}

func TestPATeamProcessAdmissionAndDeterminism(t *testing.T) {
	for _, args := range [][]string{{"tree"}, {"tree", "-roles=structure", "free-form input"}} {
		got := execute(t, "pa", args...)
		if got.code != 2 || len(got.stdout) != 0 || len(got.stderr) == 0 {
			t.Fatalf("%v: expected usage refusal, got %+v", args, got)
		}
	}
	want := expectedTeamReport("completed", 2, 2)
	full := execute(t, "pa", "tree", "-roles=structure,copy", "-max-children=2", "-budget=2")
	checkTeamProcess(t, full, 0, want)
	reversed := execute(t, "pa", "tree", "-roles=copy,structure")
	checkTeamProcess(t, reversed, 0, want)
	if !bytes.Equal(full.stdout, reversed.stdout) {
		t.Fatal("role order changed the aggregate output")
	}
	checkTeamProcess(t, execute(t, "pa", "tree", "-roles=structure", "-max-children=1", "-budget=1"), 0, expectedTeamReport("partial", 1, 1))
	for _, fail := range []struct {
		args          []string
		count, budget int
	}{
		{[]string{"-roles=structure,unlisted"}, 2, 2},
		{[]string{"-roles=structure,structure"}, 2, 2},
		{[]string{"-roles=structure,copy", "-max-children=1"}, 1, 2},
		{[]string{"-roles=structure,copy", "-budget=1"}, 2, 1},
	} {
		args := append([]string{"tree"}, fail.args...)
		checkTeamProcess(t, execute(t, "pa", args...), 3, expectedTeamReport("denied", fail.count, fail.budget))
	}
}

type teamWorkspaceReply struct {
	workspaceDemoRow
	Team *teamFixtureReport `json:"team"`
}

func invokeTeamWorkspace(t *testing.T, w workspaceFixture, action, id, version string, exit int, state string) teamWorkspaceReply {
	t.Helper()
	args := []string{"-workspace-demo=" + action, "-team-draft", "-workspace=" + w.workspace, "-state=" + w.state, "-run-id=" + id}
	if version != "" {
		args = append(args, "-expect-version="+version)
	}
	got := execute(t, "pa", args...)
	if got.code != exit || (exit == 0 && len(got.stderr) != 0) {
		t.Fatalf("%s: exit=%d want=%d stdout=%q stderr=%q", action, got.code, exit, got.stdout, got.stderr)
	}
	rows := lines[teamWorkspaceReply](t, got.stdout)
	if len(rows) != 1 || rows[0].State != state || (rows[0].Team != nil) != (action == "preview") {
		t.Fatalf("%s: unexpected response %s", action, got.stdout)
	}
	return rows[0]
}

func TestPATeamDraftRequiresHostDecision(t *testing.T) {
	w := setupWorkspaceFixture(t)
	plain := w.review(t, "legacy-no-team") // old strict wire parser rejects surprise provenance
	before := workspaceFixtureSnapshot(t, w.workspace)
	journal := workspaceFixtureSnapshot(t, w.state)
	p := invokeTeamWorkspace(t, w, "preview", "team-approve", "", 0, "pending")
	want := expectedTeamReport("completed", 2, 2)
	if !reflect.DeepEqual(p.Team, &want) || p.After != p.Team.Draft.Replacement || p.Before != plain.Before ||
		p.Path != plain.Path || p.Version != plain.Version || p.Frame != 2 || p.RunID != "team-approve" {
		t.Fatalf("team changed the reviewed fixture or lost provenance: %+v", p)
	}
	invokeTeamWorkspace(t, w, "apply", "team-approve", p.Version, 3, "pending")
	if !reflect.DeepEqual(before, workspaceFixtureSnapshot(t, w.workspace)) ||
		!reflect.DeepEqual(journal, workspaceFixtureSnapshot(t, w.state)) {
		t.Fatal("preview or unapproved apply changed workspace or journal")
	}

	const deniedID = "team-reject"
	q := invokeTeamWorkspace(t, w, "preview", deniedID, "", 0, "pending")
	invokeTeamWorkspace(t, w, "reject", deniedID, q.Version, 0, "rejected")
	invokeTeamWorkspace(t, w, "apply", deniedID, q.Version, 3, "rejected")
	w.requireREADME(t, demoOriginal)
	w.checkStatus(t, deniedID, "rejected", demoOriginal)

	const approvedID = "team-approve"
	invokeTeamWorkspace(t, w, "approve", approvedID, p.Version, 0, "approved")
	w.requireREADME(t, demoOriginal)
	w.checkStatus(t, approvedID, "approved", demoOriginal)
	invokeTeamWorkspace(t, w, "apply", approvedID, p.Version, 0, "applied")
	w.requireREADME(t, demoReviewed)
	first, err := os.Stat(w.readme)
	if err != nil {
		t.Fatal(err)
	}
	journal = workspaceFixtureSnapshot(t, w.state)
	invokeTeamWorkspace(t, w, "apply", approvedID, p.Version, 3, "applied")
	second, err := os.Stat(w.readme)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(first, second) || !first.ModTime().Equal(second.ModTime()) ||
		!reflect.DeepEqual(journal, workspaceFixtureSnapshot(t, w.state)) {
		t.Fatal("repeating team apply modified workspace or approval state")
	}
	w.requireREADME(t, demoReviewed)
	w.checkStatus(t, approvedID, "applied", demoReviewed)
}
