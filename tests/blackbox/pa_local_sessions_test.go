package blackbox

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

type localSessionRow struct {
	ID string `json:"id"`
	Revision uint64 `json:"revision"`
}

type localSessionTurn struct {
	SessionID string `json:"session_id"`
	Revision uint64 `json:"revision"`
	OperationID string `json:"operation_id"`
	UserText string `json:"user_text"`
	AssistantText string `json:"assistant_text"`
	Receipt string `json:"review_receipt_ref"`
}

type localSessionTurnPage struct {
	Session localSessionRow `json:"session"`
	Turns []localSessionTurn `json:"turns"`
	Next uint64 `json:"next"`
	More bool `json:"more"`
}

func oneLocalSessionReply[T any](t *testing.T, stdout []byte) T {
	t.Helper()
	rows := lines[T](t, stdout)
	if len(rows) != 1 {
		t.Fatalf("wanted one JSON response, got %d", len(rows))
	}
	return rows[0]
}

func TestPALocalSessionsAcrossProcesses(t *testing.T) {
	const (
		message = "Explicit local fixture 仓颉\r\nSecond line\r\n"
		changed = "Uncommitted replacement 隔离\r\n"
		fixedReply = "[mock · local only] This is a fixed fixture reply. No model or tool was called."
	)
	state := filepath.Join(t.TempDir(), "private 会话")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	call := func(action, stdin string, want int, flags ...string) []byte {
		t.Helper()
		args := []string{"sessions", "-action=" + action}
		if action != "operation-id" {
			args = append(args, "-state="+state)
		}
		got := executeReviewWithStdin(t, stdin, append(args, flags...)...)
		if got.code != want || (len(got.stderr) == 0) != (want == 0) ||
			(want != 0 && len(got.stdout) != 0) ||
			bytes.Contains(got.stderr, []byte(message)) || bytes.Contains(got.stderr, []byte(changed)) ||
			bytes.Contains(got.stderr, []byte(state)) {
			t.Fatalf("%s: exit=%d wanted=%d stdout=%q stderr=%q", action, got.code, want, got.stdout, got.stderr)
		}
		return got.stdout
	}
	type initialized struct { Initialized bool `json:"initialized"` }
	if !oneLocalSessionReply[initialized](t, call("init", "", 0)).Initialized {
		t.Fatal("initialization not reported")
	}
	first := oneLocalSessionReply[localSessionRow](t, call("create", "", 0))
	other := oneLocalSessionReply[localSessionRow](t, call("create", "", 0))
	if first.ID == "" || other.ID == "" || first.ID == other.ID || first.Revision != 0 || other.Revision != 0 {
		t.Fatal("fresh sessions did not get distinct identities at revision zero")
	}
	type operation struct { ID string `json:"operation_id"` }
	op := oneLocalSessionReply[operation](t, call("operation-id", "", 0)).ID
	if op == "" {
		t.Fatal("missing operation identity")
	}
	sid, oid := "-session-id="+first.ID, "-operation-id="+op
	call("commit-mock", message, 2, sid, oid, "-expected-revision=0", "-message-stdin")
	call("commit-mock", message, 2, sid, oid, "-use-mock", "-message-stdin")
	call("lookup", "", 3, sid, oid)
	empty := oneLocalSessionReply[localSessionTurnPage](t, call("read", "", 0, sid))
	if empty.Session != first || len(empty.Turns) != 0 || empty.More {
		t.Fatal("refused commits changed saved history")
	}
	commit := []string{sid, oid, "-expected-revision=0", "-use-mock", "-message-stdin"}
	want := localSessionTurn{SessionID: first.ID, Revision: 1, OperationID: op, UserText: message, AssistantText: fixedReply}
	if got := oneLocalSessionReply[localSessionTurn](t, call("commit-mock", message, 0, commit...)); got != want {
		t.Fatalf("wrong committed turn: %+v", got)
	}
	if got := oneLocalSessionReply[localSessionTurn](t, call("commit-mock", message, 0, commit...)); got != want {
		t.Fatalf("exact replay did not return the same turn: %+v", got)
	}
	call("commit-mock", changed, 3, commit...)
	call("lookup", "", 3, "-session-id="+other.ID, oid)
	if got := oneLocalSessionReply[localSessionTurn](t, call("lookup", "", 0, sid, oid)); got != want {
		t.Fatalf("fresh process lookup lost the exact committed turn: %+v", got)
	}
	page := oneLocalSessionReply[localSessionTurnPage](t, call("read", "", 0, sid))
	if page.Session != (localSessionRow{ID: first.ID, Revision: 1}) || page.More || page.Next != 0 ||
		len(page.Turns) != 1 || page.Turns[0] != want {
		t.Fatalf("fresh process read saw altered or duplicate history: %+v", page)
	}
	otherPage := oneLocalSessionReply[localSessionTurnPage](t, call("read", "", 0, "-session-id="+other.ID))
	if otherPage.Session != other || len(otherPage.Turns) != 0 || otherPage.More {
		t.Fatal("a second session saw or stored the first session's turn")
	}
}
