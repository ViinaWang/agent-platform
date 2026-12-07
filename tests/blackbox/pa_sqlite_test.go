package blackbox

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
)

func TestPASQLiteStateAcrossProcesses(t *testing.T) {
	for _, tc := range []string{"applied", "rejected", "stale", "uncertain", "missing"} {
		t.Run(tc, func(t *testing.T) {
			base := t.TempDir()
			dir, state := filepath.Join(base, "workspace"), filepath.Join(base, "state #记录")
			w := workspaceFixture{workspace: dir, state: state, readme: filepath.Join(dir, "README.md")}
			for _, p := range []string{dir, state} {
				if err := os.Mkdir(p, 0700); err != nil {
					t.Fatal(err)
				}
			}
			call := func(action string, wantExit int, wantState, version string) workspaceDemoRow {
				t.Helper()
				args := []string{"-workspace-demo=" + action, "-workspace=" + dir, "-state=" + state, "-state-backend=sqlite"}
				if action != "init" {
					args = append(args, "-run-id=qa-sqlite")
				}
				if version != "" {
					args = append(args, "-expect-version="+version)
				}
				got := execute(t, "pa", args...)
				if got.code != wantExit || (wantExit == 0 && len(got.stderr) != 0) {
					t.Fatalf("%s: exit %d, want %d; stderr=%q stdout=%q", action, got.code, wantExit, got.stderr, got.stdout)
				}
				if wantState == "" {
					if len(got.stdout) != 0 {
						t.Fatalf("%s should not emit a state: %q", action, got.stdout)
					}
					return workspaceDemoRow{}
				}
				rows := lines[workspaceDemoRow](t, got.stdout)
				if len(rows) != 1 || rows[0].State != wantState {
					t.Fatalf("%s: want one %q reply, got %+v", action, wantState, rows)
				}
				return rows[0]
			}
			call("init", 0, "initialized", "")
			db := filepath.Join(state, "pa-state.sqlite3")
			if stat, err := os.Stat(db); err != nil || stat.Size() == 0 {
				t.Fatalf("missing database: %v", err)
			}
			p := call("preview", 0, "pending", "")
			if p.Before != demoOriginal || p.After != demoReviewed || p.Version != fixtureDigest(demoOriginal) {
				t.Fatalf("unexpected preview: %+v", p)
			}
			asFiles := execute(t, "pa", "-workspace-demo=status", "-workspace="+dir, "-state="+state, "-run-id=qa-sqlite")
			if asFiles.code == 0 {
				t.Fatal("SQLite pair opened with legacy backend")
			}
			if tc == "rejected" {
				call("reject", 0, "rejected", p.Version)
			} else {
				call("approve", 0, "approved", p.Version)
			}
			w.requireREADME(t, demoOriginal)
			switch tc {
			case "missing":
				if err := os.Remove(db); err != nil {
					t.Fatal(err)
				}
				call("apply", 1, "", p.Version)
				if _, err := os.Stat(db); !os.IsNotExist(err) {
					t.Fatalf("state file silently recreated: %v", err)
				}
			case "rejected":
				call("apply", 3, "rejected", p.Version)
			case "stale":
				const edited = "manually edited"
				if err := os.WriteFile(w.readme, []byte(edited), 0600); err != nil {
					t.Fatal(err)
				}
				call("apply", 3, "stale", p.Version)
				w.requireREADME(t, edited)
				call("status", 0, "stale", "")
				return
			case "uncertain":
				// Build a fixture intent through the actual adapter, then
				// start a new CLI process instead of replaying it.
				canon, err := filepath.EvalSymlinks(dir)
				if err != nil {
					t.Fatal(err)
				}
				identity := readWorkspaceFixtureFile(t, filepath.Join(state, ".pa-review-demo"))
				l, err := journal.OpenSQLite(state, identity, false)
				if err != nil {
					t.Fatal(err)
				}
				bind := policy.Binding(canon, p.ID, p.Path, p.Version, policy.Digest(p.After))
				beginErr := l.Begin(p.ID, bind)
				closeErr := l.Close()
				if beginErr != nil || closeErr != nil {
					t.Fatalf("fixture intent: %v %v", beginErr, closeErr)
				}
				call("status", 0, "uncertain", "")
				call("apply", 3, "uncertain", p.Version)
				w.requireREADME(t, demoOriginal)
				if err := os.WriteFile(w.readme, []byte(demoReviewed), 0600); err != nil {
					t.Fatal(err)
				}
				call("apply", 3, "uncertain", p.Version)
				w.requireREADME(t, demoReviewed)
				return
			case "applied":
				call("apply", 0, "applied", p.Version)
				call("status", 0, "applied", "")
				call("apply", 3, "applied", p.Version)
				w.requireREADME(t, demoReviewed)
				return
			}
			w.requireREADME(t, demoOriginal)
		})
	}
}
