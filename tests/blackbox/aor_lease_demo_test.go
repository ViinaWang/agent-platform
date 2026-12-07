package blackbox

import (
	"bytes"
	"reflect"
	"testing"
)

func TestAORLeaseDemo(t *testing.T) {
	type report struct {
		Version           int   `json:"version"`
		Workers           int   `json:"workers"`
		Tasks             int   `json:"tasks"`
		Tick              int64 `json:"virtual_tick"`
		Requeued          []int `json:"requeued"`
		OldEpoch          int   `json:"old_epoch"`
		ReplacementEpoch  int   `json:"replacement_epoch"`
		ReplacementWorker int   `json:"replacement_worker"`
		RejectedWrites    int   `json:"rejected_writes"`
		Completed         int   `json:"completed"`
		Canceled          int   `json:"canceled"`
	}
	got := execute(t, "aor", "lease-demo")
	if got.code != 0 || len(got.stderr) != 0 {
		t.Fatalf("exit %d: %s", got.code, got.stderr)
	}
	want := report{Version: 1, Workers: 3, Tasks: 4, Tick: 3, Requeued: []int{1, 3},
		OldEpoch: 1, ReplacementEpoch: 2, ReplacementWorker: 3, RejectedWrites: 2, Completed: 3, Canceled: 1}
	if rows := lines[report](t, got.stdout); !reflect.DeepEqual(rows, []report{want}) {
		t.Fatalf("got %+v, want %+v", rows, want)
	}
	again := execute(t, "aor", "lease-demo")
	if again.code != 0 || len(again.stderr) != 0 || !bytes.Equal(got.stdout, again.stdout) {
		t.Fatal("new process changed deterministic demo")
	}
	for _, arg := range []string{"extra", "-remote"} {
		bad := execute(t, "aor", "lease-demo", arg)
		if bad.code != 2 || len(bad.stdout) != 0 || len(bad.stderr) == 0 {
			t.Fatalf("expected format error for %q: %+v", arg, bad)
		}
	}
}
