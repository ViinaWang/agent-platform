package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/filereview"
)

func TestReviewFileCLIUsesExactPresentedToken(t *testing.T) {
	root, state := t.TempDir(), t.TempDir()
	path := filepath.Join(root, "guide.md")
	if err := os.WriteFile(path, []byte("original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	base := []string{"-workspace="+root, "-state="+state, "-target=guide.md", "-state-backend=files"}
	call := func(want int, draft string, args ...string) filereview.Reply {
		t.Helper()
		cmd := append(append([]string(nil), base...), args...)
		var stdout, stderr bytes.Buffer
		code := fileReviewCommand(t.Context(), cmd, strings.NewReader(draft), &stdout, &stderr)
		if code != want {
			t.Fatalf("status=%d want=%d diagnostic=%q", code, want, stderr.String())
		}
		var reply filereview.Reply
		if err := json.Unmarshal(stdout.Bytes(), &reply); err != nil {
			t.Fatalf("invalid file review result: %v", err)
		}
		return reply
	}
	p := call(0, "replacement\n", "-action=preview", "-init-state", "-run-id=cli-review", "-draft-stdin")
	if p.Token == "" || p.Before == nil || p.After == nil || *p.Before != "original\n" || *p.After != "replacement\n" {
		t.Fatalf("invalid preview: %+v", p)
	}
	scope := []string{"-review-token="+p.Token, "-draft-stdin"}
	if got := call(3, "replacement\n", append(scope, "-action=apply")...); got.State != "pending" {
		t.Fatalf("unapproved apply state %s", got.State)
	}
	if got := call(3, "changed draft", append(scope, "-action=approve")...); got.State != "pending" {
		t.Fatalf("incorrect draft allowed: %s", got.State)
	}
	call(0, "replacement\n", append(scope, "-action=approve")...)
	if b, err := os.ReadFile(path); err != nil || string(b) != "original\n" {
		t.Fatalf("approval changed file: %q (%v)", b, err)
	}
	if got := call(0, "replacement\n", append(scope, "-action=apply")...); got.State != "applied" {
		t.Fatalf("apply state %s", got.State)
	}
	if got := call(0, "not read by status", "-action=status", "-run-id=cli-review"); got.State != "applied" || got.Before != nil || got.After != nil {
		t.Fatalf("unexpected status result %+v", got)
	}
}
