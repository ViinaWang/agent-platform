package blackbox

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type checkpointStatus struct {
	Tick     int64             `json:"tick"`
	Tasks    int   `json:"tasks"`
	Active   int   `json:"active"`
	Events   int   `json:"events"`
	Done     int   `json:"done"`
	Canceled int   `json:"canceled"`
	Failed   int   `json:"failed,omitempty"`
	Budget   *checkpointBudget `json:"budget,omitempty"`
}

type checkpointBudget struct {
	StepsSpent         int `json:"steps_spent"`
	StepsReserved      int `json:"steps_reserved"`
	AgentSlotsReserved int `json:"agent_slots_reserved"`
}

func TestAORCheckpointAcrossProcesses(t *testing.T) {
	forever := checkpointStatus{Tick: 3, Tasks: 2, Events: 12, Done: 2}
	for steps, status := range []checkpointStatus{
		{Tasks: 1, Active: 1, Events: 1},
		{Tasks: 2, Active: 2, Events: 4},
		{Tasks: 2, Active: 2, Events: 6},
		{Tick: 3, Tasks: 2, Active: 1, Events: 10, Done: 1},
		forever,
	} {
		t.Run("after-"+strconv.Itoa(steps), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "pending task.json")
			save := execute(t, "aor", "checkpoint", "save", "-file", path, "-after", strconv.Itoa(steps))
			check(t, save, 0, []checkpointStatus{status})
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				resume := execute(t, "aor", "checkpoint", "resume", "-file", path)
				check(t, resume, 0, []checkpointStatus{forever})
			}
			conflict := execute(t, "aor", "checkpoint", "save", "-file", path)
			if conflict.code != 1 || len(conflict.stdout) != 0 || len(conflict.stderr) == 0 {
				t.Fatalf("overwriting checkpoint unexpectedly returned %+v", conflict)
			}
			maintained, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(original, maintained) {
				t.Fatal("save conflict or resume changed the snapshot", err)
			}
		})
	}
}

func TestAORRejectsBrokenCheckpointFile(t *testing.T) {
	for _, tc := range []struct {
		data string
		message string
	}{
		{`{"version":1`, "invalid or corrupt AOR checkpoint"},
		{`{"version":3}`, "unsupported AOR checkpoint version"},
	} {
		path := filepath.Join(t.TempDir(), "broken.json")
		if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		got := execute(t, "aor", "checkpoint", "resume", "-file", path)
		if got.code != 1 || len(got.stdout) != 0 || !strings.Contains(string(got.stderr), tc.message) {
			t.Fatalf("bad checkpoint rejection: %+v", got)
		}
	}
}

func TestAORResumesTheSavedWorkload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seeded failure.json")
	save := execute(t, "aor", "checkpoint", "save", "-file", path, "-after=2", "-fail-leaf")
	check(t, save, 0, []checkpointStatus{{Tasks: 2, Active: 2, Events: 6}})
	resume := execute(t, "aor", "checkpoint", "resume", "-file", path)
	check(t, resume, 0, []checkpointStatus{{Tick: 3, Tasks: 2, Events: 12, Failed: 2}})
}

func checkBudgetCheckpoint(t *testing.T, got result, want checkpointStatus) {
	t.Helper()
	check(t, got, 0, []checkpointStatus{want})
}

func TestAORBudgetCheckpointAcrossProcesses(t *testing.T) {
	for _, tc := range []struct {
		after    string
		before   checkpointStatus
		canceled checkpointStatus
	}{
		{
			after: "2",
			before: checkpointStatus{Tasks: 2, Active: 2, Events: 6,
				Budget: &checkpointBudget{StepsSpent: 2, StepsReserved: 2, AgentSlotsReserved: 2}},
			canceled: checkpointStatus{Tasks: 2, Events: 8, Canceled: 2,
				Budget: &checkpointBudget{StepsSpent: 2}},
		},
		{
			after: "3",
			before: checkpointStatus{Tick: 3, Tasks: 2, Active: 1, Events: 10, Done: 1,
				Budget: &checkpointBudget{StepsSpent: 3, StepsReserved: 1, AgentSlotsReserved: 1}},
			canceled: checkpointStatus{Tick: 3, Tasks: 2, Events: 11, Done: 1, Canceled: 1,
				Budget: &checkpointBudget{StepsSpent: 3}},
		},
	} {
		t.Run("after-"+tc.after, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "budget checkpoint.json")
			checkBudgetCheckpoint(t, execute(t, "aor", "checkpoint", "save", "-file", path, "-budgeted", "-after", tc.after), tc.before)
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var header struct{ Version int }
			if err := json.Unmarshal(original, &header); err != nil || header.Version != 2 {
				t.Fatalf("expected v2 checkpoint: version=%d err=%v", header.Version, err)
			}

			// These are separate executable invocations. Neither cancellation
			// nor completion may rewrite the source or resubmit its tasks.
			checkBudgetCheckpoint(t, execute(t, "aor", "checkpoint", "resume", "-file", path, "-cancel"), tc.canceled)
			checkBudgetCheckpoint(t, execute(t, "aor", "checkpoint", "resume", "-file", path),
				checkpointStatus{Tick: 3, Tasks: 2, Events: 12, Done: 2, Budget: &checkpointBudget{StepsSpent: 4}})
			checkBudgetCheckpoint(t, execute(t, "aor", "checkpoint", "resume", "-file", path, "-cancel"), tc.canceled)
			retained, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(original, retained) {
				t.Fatal("repeated independent resumes modified the checkpoint", err)
			}

			corrupt := bytes.Replace(original, []byte(`"agent_slots":2`), []byte(`"agent_slots":0`), 1)
			if bytes.Equal(corrupt, original) {
				t.Fatal("v2 file had no budget limit to mutate")
			}
			badPath := filepath.Join(t.TempDir(), "mutated budget.json")
			if err := os.WriteFile(badPath, corrupt, 0600); err != nil {
				t.Fatal(err)
			}
			got := execute(t, "aor", "checkpoint", "resume", "-file", badPath, "-cancel")
			if got.code != 1 || len(got.stdout) != 0 || !strings.Contains(string(got.stderr), "checksum mismatch") {
				t.Fatalf("corrupted v2 budget was not rejected: %+v", got)
			}
		})
	}
}

func TestAORCheckpointRejectsWrongModeFlags(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no file.json")
	for _, args := range [][]string{
		{"save", "-file", path, "-cancel"},
		{"resume", "-file", path, "-budgeted"},
		{"resume", "-file", path, "-cancel=invalid"},
	} {
		got := execute(t, "aor", append([]string{"checkpoint"}, args...)...)
		if got.code != 2 || len(got.stdout) != 0 || len(got.stderr) == 0 {
			t.Fatalf("expected usage failure for %v, got %+v", args, got)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("invalid controls touched checkpoint path: %v", err)
	}
}
