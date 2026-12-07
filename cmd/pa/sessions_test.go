package main

import (
	"os"
	"path/filepath"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionclient"
)

func TestSessionsCommandRequiresExplicitMockAndReadsCommittedHistory(t *testing.T) {
	state := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	call := func(want int, input io.Reader, flags ...string) []byte {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if got := sessionsCommand(t.Context(), flags, input, &stdout, &stderr); got != want {
			t.Fatalf("status=%d want=%d diagnostic=%q", got, want, stderr.String())
		}
		return stdout.Bytes()
	}
	stateArg := "-state=" + state
	call(0, nil, "-action=init", stateArg)
	var s contracts.Session
	if err := json.Unmarshal(call(0, nil, "-action=create", stateArg), &s); err != nil || s.ID == "" {
		t.Fatalf("session create: %+v (%v)", s, err)
	}
	sid, op := "-session-id="+string(s.ID), "-operation-id="+string(sessionclient.NewOperationID())
	unread := readFunc(func([]byte) (int, error) {
		t.Fatal("stdin was read without explicit mock consent")
		return 0, io.EOF
	})
	call(2, unread, "-action=commit-mock", stateArg, sid, op, "-message-stdin", "-expected-revision=0")
	call(2, unread, "-action=commit-mock", stateArg, sid, op, "-message-stdin", "-use-mock")
	const fixture = "explicit fixture 仓颉\r\n"
	args := []string{"-action=commit-mock", stateArg, sid, op, "-message-stdin", "-use-mock", "-expected-revision=0"}
	var one contracts.Turn
	if err := json.Unmarshal(call(0, strings.NewReader(fixture), args...), &one); err != nil ||
		one.AssistantText != sessionclient.MockResponse || one.UserText != fixture || one.Revision != 1 {
		t.Fatalf("mock result: %+v (%v)", one, err)
	}
	var page contracts.TurnPage
	if err := json.Unmarshal(call(0, unread, "-action=read", stateArg, sid), &page); err != nil ||
		page.Session.Revision != 1 || len(page.Turns) != 1 || page.Turns[0] != one {
		t.Fatalf("reopened stored turn: %+v (%v)", page, err)
	}
}
