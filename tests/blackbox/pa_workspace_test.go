package blackbox

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	demoOriginal = "# Demo README\n\nOriginal mock documentation.\n"
	demoReviewed = "# Demo README\n\nReviewed mock update.\n"
)

type workspaceDemoRow struct {
	State          string `json:"state"`
	RunID          string `json:"run_id"`
	Frame          uint64 `json:"frame"`
	ID             string `json:"id"`
	Path           string `json:"path"`
	Version        string `json:"version"`
	Before         string `json:"before"`
	After          string `json:"after"`
	CurrentVersion string `json:"current_version"`
}

type workspaceFixture struct {
	workspace string
	state     string
	readme    string
}

func setupWorkspaceFixture(t *testing.T) workspaceFixture {
	t.Helper()
	base := t.TempDir()
	w := workspaceFixture{
		workspace: filepath.Join(base, "workspace 测试"),
		state:     filepath.Join(base, "private state"),
	}
	w.readme = filepath.Join(w.workspace, "README.md")
	for _, dir := range []string{w.workspace, w.state} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	w.invoke(t, "init", "", "", 0, "initialized")
	w.requireREADME(t, demoOriginal)
	return w
}

func (w workspaceFixture) invoke(t *testing.T, operation, runID, version string, wantExit int, wantState string) workspaceDemoRow {
	t.Helper()
	args := []string{"-workspace-demo=" + operation, "-workspace=" + w.workspace, "-state=" + w.state}
	if runID != "" {
		args = append(args, "-run-id="+runID)
	}
	if version != "" {
		args = append(args, "-expect-version="+version)
	}
	got := execute(t, "pa", args...)
	if got.code != wantExit || (wantExit == 0 && len(got.stderr) != 0) {
		t.Fatalf("%s: exit %d, want %d; stderr=%q stdout=%q", operation, got.code, wantExit, got.stderr, got.stdout)
	}
	rows := lines[workspaceDemoRow](t, got.stdout)
	if len(rows) != 1 || rows[0].State != wantState {
		t.Fatalf("%s: want one %q reply, got %+v", operation, wantState, rows)
	}
	return rows[0]
}

func (w workspaceFixture) requireREADME(t *testing.T, want string) {
	t.Helper()
	if got := readWorkspaceFixtureFile(t, w.readme); got != want {
		t.Fatalf("README bytes = %q; want %q", got, want)
	}
}

func readWorkspaceFixtureFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fixtureDigest(s string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s)))
}

func workspaceFixtureSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			got[rel] = "dir"
		case entry.Type().IsRegular():
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			got[rel] = "file:" + string(b)
		default:
			return fmt.Errorf("unexpected fixture entry type: %q", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (w workspaceFixture) review(t *testing.T, runID string) workspaceDemoRow {
	t.Helper()
	workspaceBefore := workspaceFixtureSnapshot(t, w.workspace)
	journalBefore := workspaceFixtureSnapshot(t, w.state)
	p := w.invoke(t, "preview", runID, "", 0, "pending")
	if p.RunID != runID || p.Frame != 2 || p.Path != "README.md" ||
		p.Before != demoOriginal || p.After != demoReviewed || p.Version != fixtureDigest(demoOriginal) {
		t.Fatalf("unexpected preview %+v", p)
	}
	if id, err := hex.DecodeString(p.ID); err != nil || len(id) != sha256.Size || p.ID != strings.ToLower(p.ID) {
		t.Fatalf("invalid proposal identifier %q", p.ID)
	}
	w.checkStatus(t, runID, "pending", demoOriginal)
	if !reflect.DeepEqual(workspaceFixtureSnapshot(t, w.workspace), workspaceBefore) ||
		!reflect.DeepEqual(workspaceFixtureSnapshot(t, w.state), journalBefore) {
		t.Fatal("preview or status changed the workspace or private journal")
	}
	return p
}

func (w workspaceFixture) checkStatus(t *testing.T, runID, wantState, wantREADME string) {
	t.Helper()
	s := w.invoke(t, "status", runID, "", 0, wantState)
	if want := fixtureDigest(wantREADME); s.CurrentVersion != want {
		t.Fatalf("status current digest = %q; want %q", s.CurrentVersion, want)
	}
}

func TestPAWorkspaceApprovalAndReplay(t *testing.T) {
	const runID = "qa-approve"
	w := setupWorkspaceFixture(t)
	p := w.review(t, runID)
	w.invoke(t, "apply", runID, p.Version, 3, "pending")
	w.requireREADME(t, demoOriginal)
	w.invoke(t, "approve", runID, p.Version, 0, "approved")
	w.requireREADME(t, demoOriginal)
	w.checkStatus(t, runID, "approved", demoOriginal)

	w.invoke(t, "apply", runID, p.Version, 0, "applied")
	w.requireREADME(t, demoReviewed)
	beforeRepeat, err := os.Stat(w.readme)
	if err != nil {
		t.Fatal(err)
	}
	journalBefore := workspaceFixtureSnapshot(t, w.state)
	w.invoke(t, "apply", runID, p.Version, 3, "applied")
	w.requireREADME(t, demoReviewed)
	afterRepeat, err := os.Stat(w.readme)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(beforeRepeat, afterRepeat) || !beforeRepeat.ModTime().Equal(afterRepeat.ModTime()) ||
		!reflect.DeepEqual(workspaceFixtureSnapshot(t, w.state), journalBefore) {
		t.Fatal("repeat apply modified the file or journal")
	}
	w.checkStatus(t, runID, "applied", demoReviewed)
}

func TestPAWorkspaceRejection(t *testing.T) {
	const runID = "qa-reject"
	w := setupWorkspaceFixture(t)
	p := w.review(t, runID)
	w.invoke(t, "reject", runID, p.Version, 0, "rejected")
	w.requireREADME(t, demoOriginal)
	w.invoke(t, "apply", runID, p.Version, 3, "rejected")
	w.requireREADME(t, demoOriginal)
	w.checkStatus(t, runID, "rejected", demoOriginal)
}

func TestPAWorkspaceStaleDoesNotOverwrite(t *testing.T) {
	const (
		runID = "qa-stale"
		edit  = "# Demo README\n\nManually edited 内容.\n"
	)
	w := setupWorkspaceFixture(t)
	p := w.review(t, runID)
	w.invoke(t, "approve", runID, p.Version, 0, "approved")
	w.requireREADME(t, demoOriginal)
	if err := os.WriteFile(w.readme, []byte(edit), 0600); err != nil {
		t.Fatal(err)
	}
	w.invoke(t, "apply", runID, p.Version, 3, "stale")
	w.requireREADME(t, edit)
	w.checkStatus(t, runID, "stale", edit)
}

func TestPAWorkspaceUncertainDoesNotReplay(t *testing.T) {
	const runID = "qa-uncertain"
	w := setupWorkspaceFixture(t)
	p := w.review(t, runID)
	w.invoke(t, "approve", runID, p.Version, 0, "approved")

	// Fabricate an interrupted operation in this private fixture only: the
	// actual approval is created by the compiled CLI. A valid intent with
	// no outcome models a termination on either side of the file rename.
	decision := readWorkspaceFixtureFile(t, filepath.Join(w.state, p.ID+".decision"))
	binding, ok := strings.CutPrefix(decision, "approved ")
	rawBinding := strings.TrimSuffix(binding, "\n")
	if decoded, err := hex.DecodeString(rawBinding); !ok || err != nil || len(decoded) != sha256.Size || binding == rawBinding {
		t.Fatalf("unexpected approval marker %q", decision)
	}
	intent, err := os.OpenFile(filepath.Join(w.state, p.ID+".intent"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := intent.WriteString("uncertain " + binding)
	closeErr := intent.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatalf("could not stage fixture intent: write=%v close=%v", writeErr, closeErr)
	}

	journalBefore := workspaceFixtureSnapshot(t, w.state)
	w.checkStatus(t, runID, "uncertain", demoOriginal)
	w.invoke(t, "apply", runID, p.Version, 3, "uncertain")
	w.requireREADME(t, demoOriginal)

	if err := os.WriteFile(w.readme, []byte(demoReviewed), 0600); err != nil {
		t.Fatal(err)
	}
	w.checkStatus(t, runID, "uncertain", demoReviewed)
	w.invoke(t, "apply", runID, p.Version, 3, "uncertain")
	w.requireREADME(t, demoReviewed)
	if !reflect.DeepEqual(workspaceFixtureSnapshot(t, w.state), journalBefore) {
		t.Fatal("uncertain recovery modified the private journal")
	}
}
