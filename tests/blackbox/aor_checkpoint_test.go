package blackbox

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type checkpointStatus struct {
	Tick     int64 `json:"tick"`
	Tasks    int   `json:"tasks"`
	Active   int   `json:"active"`
	Events   int   `json:"events"`
	Done     int   `json:"done"`
	Canceled int   `json:"canceled"`
	Failed   int   `json:"failed,omitempty"`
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
