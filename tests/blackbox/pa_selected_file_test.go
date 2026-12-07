package blackbox

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type selectedFileReply struct {
	State     string `json:"state"`
	RunID     string `json:"run_id"`
	Reference *struct {
		RunID              string `json:"run_id"`
		Frame              uint64 `json:"frame"`
		ID                 string `json:"id"`
		Path               string `json:"path"`
		Version            string `json:"version"`
		ReplacementVersion string `json:"replacement_version"`
		Stamp              string `json:"stamp"`
	} `json:"reference"`
	Token  string  `json:"review_token"`
	Before *string `json:"before"`
	After  *string `json:"after"`
}

func executeReviewWithStdin(t *testing.T, input string, args ...string) result {
	t.Helper()
	dir := os.Getenv("AGENT_BIN_DIR")
	if dir == "" {
		if os.Getenv("AGENT_REQUIRE_BIN") == "1" {
			t.Fatal("explicit executable checks require AGENT_BIN_DIR")
		}
		t.Skip("requires compiled PA via AGENT_BIN_DIR")
	}
	name := "pa"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, name), args...)
	cmd.Dir, cmd.Stdin = t.TempDir(), strings.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	code := 0
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if ctx.Err() != nil || !errors.As(err, &exit) {
			t.Fatalf("could not run compiled PA: %v (%v)", err, ctx.Err())
		}
		code = exit.ExitCode()
	}
	return result{stdout: stdout.Bytes(), stderr: stderr.Bytes(), code: code}
}

func TestPASelectedFileReviewAcrossProcesses(t *testing.T) {
	const (
		target     = "docs/guide.md"
		original   = "Original review\r\n原稿\r\n"
		reviewed   = "Reviewed replacement\r\n仓颉\r\n"
		wrongDraft = "Unreviewed replacement"
		manual     = "Unrelated manual edit\r\n"
		canary     = "Unselected sibling"
	)
	for _, backend := range []string{"files", "sqlite"} {
		t.Run(backend, func(t *testing.T) {
			base := t.TempDir()
			root, state := filepath.Join(base, "workspace 工作区"), filepath.Join(base, "private state")
			if err := os.MkdirAll(filepath.Join(root, "docs"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(state, 0700); err != nil {
				t.Fatal(err)
			}
			file, sibling := filepath.Join(root, filepath.FromSlash(target)), filepath.Join(root, "docs", "untouched.txt")
			write := func(path, value string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			checkBytes := func(want string) {
				t.Helper()
				if readWorkspaceFixtureFile(t, file) != want || readWorkspaceFixtureFile(t, sibling) != canary {
					t.Fatal("selected bytes or unselected sibling do not match the fixture")
				}
			}
			write(file, original)
			write(sibling, canary)
			call := func(action, runID, token, input string, create bool, exit int, stateName string) selectedFileReply {
				t.Helper()
				args := []string{"review-file", "-action=" + action, "-workspace=" + root, "-state=" + state, "-target=" + target, "-state-backend=" + backend}
				if runID != "" {
					args = append(args, "-run-id="+runID)
				}
				if token != "" {
					args = append(args, "-review-token="+token)
				}
				if create {
					args = append(args, "-init-state")
				}
				if action != "status" {
					args = append(args, "-draft-stdin")
				}
				got := executeReviewWithStdin(t, input, args...)
				if got.code != exit || (len(got.stderr) == 0) != (exit == 0) || bytes.Contains(got.stderr, []byte(wrongDraft)) {
					t.Fatalf("%s: exit=%d wanted=%d stderr=%q stdout=%q", action, got.code, exit, got.stderr, got.stdout)
				}
				rows := lines[selectedFileReply](t, got.stdout)
				if len(rows) != 1 || rows[0].State != stateName || rows[0].RunID == "" {
					t.Fatalf("%s: unexpected state %s", action, got.stdout)
				}
				if action != "preview" && (rows[0].Reference != nil || rows[0].Token != "" || rows[0].Before != nil || rows[0].After != nil) {
					t.Fatalf("%s returned review content or reference unexpectedly", action)
				}
				return rows[0]
			}
			preview := func(id, before, after string, create bool) string {
				t.Helper()
				p := call("preview", id, "", after, create, 0, "pending")
				if p.Token == "" || p.RunID != id || p.Reference == nil || p.Before == nil || p.After == nil ||
					*p.Before != before || *p.After != after || p.Reference.Path != target || p.Reference.RunID != id ||
					p.Reference.Frame != 1 || len(p.Reference.ID) != 64 || len(p.Reference.Stamp) != 64 ||
					p.Reference.Version != fixtureDigest(before) || p.Reference.ReplacementVersion != fixtureDigest(after) {
					t.Fatal("preview lost exact old/new bytes, digests, target or run identity")
				}
				checkBytes(before)
				return p.Token
			}

			token := preview("qa-apply", original, reviewed, true)
			call("apply", "", token, reviewed, false, 3, "pending")
			call("approve", "", token, wrongDraft, false, 3, "pending")
			call("approve", "", token, reviewed, false, 0, "approved")
			call("status", "qa-apply", "", "", false, 0, "approved")
			call("apply", "", token, wrongDraft, false, 3, "approved")
			checkBytes(original)
			call("apply", "", token, reviewed, false, 0, "applied")
			checkBytes(reviewed)
			call("status", "qa-apply", "", "", false, 0, "applied")
			first, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			call("apply", "", token, reviewed, false, 3, "applied")
			second, err := os.Stat(file)
			if err != nil || !os.SameFile(first, second) || !first.ModTime().Equal(second.ModTime()) {
				t.Fatalf("repeat apply changed the selected file: %v", err)
			}
			checkBytes(reviewed)

			stale := preview("qa-stale", reviewed, original, false)
			call("approve", "", stale, original, false, 0, "approved")
			checkBytes(reviewed)
			write(file, manual)
			call("apply", "", stale, original, false, 3, "stale")
			call("status", "qa-stale", "", "", false, 0, "stale")
			checkBytes(manual)
		})
	}
}
