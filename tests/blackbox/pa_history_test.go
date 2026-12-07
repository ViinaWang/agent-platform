package blackbox

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

type historyRun struct {
	Session uint64 `json:"session_id"`
	ID      uint64 `json:"run_id"`
	State   string `json:"state"`
	Last    uint64 `json:"last_sequence"`
}

func TestPAHistoryRedactedPagingAcrossProcesses(t *testing.T) {
	state := filepath.Join(t.TempDir(), "run history #记录")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	call := func(want int, action string, flags ...string) []byte {
		t.Helper()
		args := append([]string{"history", action, "-state=" + state}, flags...)
		r := execute(t, "pa", args...)
		if r.code != want {
			t.Fatalf("%s: exit=%d, want=%d stdout=%q stderr=%q", action, r.code, want, r.stdout, r.stderr)
		}
		out := []byte(r.stdout)
		for _, secret := range []string{"Inspecting documentation.", "Reviewing the sample.", "Drafting a summary.", "history-fixture", state, "\"text\""} {
			if bytes.Contains(out, []byte(secret)) || bytes.Contains([]byte(r.stderr), []byte(secret)) {
				t.Fatalf("%s exposed fixture payload or path", action)
			}
		}
		if want != 0 && len(out) != 0 {
			t.Fatalf("%s emitted history for rejected invocation", action)
		}
		return out
	}
	call(1, "list", "-session=7")
	call(0, "init")
	for _, session := range []string{"-session=7", "-session=8", "-session=7"} {
		runs := lines[historyRun](t, call(0, "fixture", session))
		if len(runs) != 1 || runs[0].State != "completed" || runs[0].Last != 5 {
			t.Fatalf("fixture history: %+v", runs)
		}
	}
	first := lines[struct {
		Runs []historyRun `json:"runs"`
		Next   uint64 `json:"next_cursor"`
		More   bool `json:"more"`
	}](t, call(0, "list", "-session=7", "-limit=1"))
	if len(first) != 1 || len(first[0].Runs) != 1 || first[0].Runs[0].ID != 1 || first[0].Next != 1 || !first[0].More {
		t.Fatalf("first run page: %+v", first)
	}
	second := lines[struct {
		Runs []historyRun `json:"runs"`
		Next   uint64 `json:"next_cursor"`
		More   bool `json:"more"`
	}](t, call(0, "list", "-session=7", "-after=1", "-limit=1"))
	if len(second) != 1 || len(second[0].Runs) != 1 || second[0].Runs[0].ID != 3 || second[0].Next != 3 || second[0].More {
		t.Fatalf("second run page: %+v", second)
	}
	if rows := lines[historyRun](t, call(0, "status", "-session=7", "-run=1")); len(rows) != 1 || rows[0].Last != 5 {
		t.Fatalf("status: %+v", rows)
	}
	call(3, "status", "-session=8", "-run=1")
	call(3, "read", "-session=7", "-run=2")
	type event struct {
		Sequence uint64 `json:"sequence"`
		Kind     string `json:"kind"`
	}
	type page struct {
		Run    historyRun `json:"run"`
		Events []event `json:"events"`
		Next   uint64 `json:"next_cursor"`
		More   bool `json:"more"`
	}
	before := lines[page](t, call(0, "read", "-session=7", "-run=1", "-limit=2"))
	if len(before) != 1 || len(before[0].Events) != 2 || before[0].Events[0] != (event{1, "run.started"}) ||
		before[0].Events[1] != (event{2, "run.delta"}) || before[0].Next != 2 || !before[0].More || before[0].Run != (historyRun{7, 1, "completed", 5}) {
		t.Fatalf("events first: %+v", before)
	}
	after := lines[page](t, call(0, "read", "-session=7", "-run=1", "-after=2", "-limit=3"))
	if len(after) != 1 || len(after[0].Events) != 3 || after[0].Events[2] != (event{5, "run.completed"}) ||
		after[0].Next != 5 || after[0].More {
		t.Fatalf("events resumed: %+v", after)
	}
	db, err := os.ReadFile(filepath.Join(state, "pa-history.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{"Inspecting documentation.", "Reviewing the sample.", "Drafting a summary.", "history-fixture", state} {
		if bytes.Contains(db, []byte(payload)) {
			t.Fatal("fixture payload persisted in database")
		}
	}
}
