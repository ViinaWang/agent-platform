// Package blackbox checks only the built executables and wire output.
package blackbox

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

type result struct {
	stdout, stderr []byte
	code           int
}

func execute(t *testing.T, name string, args ...string) result {
	t.Helper()
	dir := os.Getenv("AGENT_BIN_DIR")
	if dir == "" {
		if os.Getenv("AGENT_REQUIRE_BIN") == "1" {
			t.Fatal("explicit executable checks require AGENT_BIN_DIR")
		}
		t.Skip("requires GitHub Actions artifacts via AGENT_BIN_DIR")
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, name), args...)
	cmd.Dir = t.TempDir()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if ctx.Err() != nil || !errors.As(err, &exit) {
			t.Fatalf("could not execute %s: %v (%v)", name, err, ctx.Err())
		}
		code = exit.ExitCode()
	}
	return result{stdout: stdout.Bytes(), stderr: stderr.Bytes(), code: code}
}

func lines[T any](t *testing.T, b []byte) []T {
	t.Helper()
	if len(b) == 0 || b[len(b)-1] != '\n' {
		t.Fatalf("expected newline-terminated JSONL, got %q", b)
	}
	var out []T
	scanner := bufio.NewScanner(bytes.NewReader(b))
	for scanner.Scan() {
		var row T
		d := json.NewDecoder(bytes.NewReader(scanner.Bytes()))
		d.DisallowUnknownFields()
		if err := d.Decode(&row); err != nil {
			t.Fatalf("invalid JSONL row %q: %v", scanner.Bytes(), err)
		}
		var extra any
		if err := d.Decode(&extra); err != io.EOF {
			t.Fatalf("extra content in JSONL row %q: %v", scanner.Bytes(), err)
		}
		out = append(out, row)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

type paRow struct {
	Version int    `json:"version"`
	RunID   string `json:"run_id"`
	Seq     int    `json:"seq"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
}

func pa(seq int, kind, text string) paRow { return paRow{1, "pa-demo", seq, kind, text} }

func check[T comparable](t *testing.T, got result, wantExit int, want []T) {
	t.Helper()
	if got.code != wantExit || len(got.stderr) != 0 {
		t.Fatalf("exit=%d, want %d, stderr=%q", got.code, wantExit, got.stderr)
	}
	if actual := lines[T](t, got.stdout); !reflect.DeepEqual(actual, want) {
		t.Fatalf("got %+v, want %+v", actual, want)
	}
}

func TestPASeedAndCancellation(t *testing.T) {
	fixture := []paRow{
		pa(1, "run.started", ""),
		pa(2, "run.delta", "Reviewing the sample."),
		pa(3, "run.delta", "Drafting a summary."),
		pa(4, "run.delta", "Inspecting documentation."),
		pa(5, "run.completed", ""),
	}
	check(t, execute(t, "pa", "-seed=7"), 0, fixture)
	check(t, execute(t, "pa", "-seed=7"), 0, fixture)
	check(t, execute(t, "pa", "-seed=8"), 0, []paRow{
		fixture[0],
		pa(2, "run.delta", "Drafting a summary."),
		pa(3, "run.delta", "Inspecting documentation."),
		pa(4, "run.delta", "Reviewing the sample."),
		fixture[4],
	})
	check(t, execute(t, "pa", "-seed=7", "-cancel-after=0"), 130, []paRow{
		fixture[0], pa(2, "run.canceled", ""),
	})
	check(t, execute(t, "pa", "-seed=7", "-cancel-after=1"), 130, []paRow{
		fixture[0], fixture[1], pa(3, "run.canceled", ""),
	})
	check(t, execute(t, "pa", "-seed=7", "-cancel-after=3"), 130, []paRow{
		fixture[0], fixture[1], fixture[2], fixture[3], pa(5, "run.canceled", ""),
	})
	check(t, execute(t, "pa", "-seed=7", "-cancel-after=4"), 0, fixture)
}

type aorRow struct {
	TaskID int    `json:"task_id"`
	Kind   string `json:"kind"`
}

func TestAORWaitWakeInOneSlot(t *testing.T) {
	check(t, execute(t, "aor", "-tasks=1"), 0, []aorRow{
		{1, "runnable"}, {1, "running"}, {1, "waiting"},
		{1, "runnable"}, {1, "running"}, {1, "completed"},
	})
	check(t, execute(t, "aor", "-tasks=2"), 0, []aorRow{
		{1, "runnable"}, {2, "runnable"},
		{1, "running"}, {1, "waiting"}, {2, "running"}, {2, "waiting"},
		{1, "runnable"}, {2, "runnable"},
		{1, "running"}, {1, "completed"}, {2, "running"}, {2, "completed"},
	})
}

func TestCLIInvalidArguments(t *testing.T) {
	for _, tc := range []struct {
		app, arg string
	}{
		{"pa", "-seed=-1"}, {"pa", "-cancel-after=-2"}, {"pa", "extra"},
		{"aor", "-tasks=0"}, {"aor", "-tasks=10001"}, {"aor", "-unknown"},
	} {
		t.Run(tc.app+"/"+tc.arg, func(t *testing.T) {
			got := execute(t, tc.app, tc.arg)
			if got.code != 2 || len(got.stdout) != 0 || len(got.stderr) == 0 {
				t.Fatalf("expected usage error, got %+v", got)
			}
		})
	}
}
