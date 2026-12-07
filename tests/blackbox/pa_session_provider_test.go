package blackbox

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type sessionProviderWire struct {
	Kind string `json:"kind"`
	Preview *struct {
		Plan struct {
			SessionID string
			Expected uint64
			History struct { First, Last uint64; NoHistory bool }
			Target struct { Endpoint, Model string; MaxCompletionTokens int }
			UserText string
		}
		Turns []struct { Revision uint64; UserText, AssistantText string }
		Seal string
	} `json:"preview"`
	Confirm string `json:"confirm"`
}

func TestPANamedSessionProviderCompiledRefusesNetworkWithoutExactConsent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "trusted 会话")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	state := "-state=" + dir
	for _, a := range []string{"init", "create"} {
		got := execute(t, "pa", "sessions", "-action="+a, state)
		if got.code != 0 || len(got.stderr) != 0 {
			t.Fatalf("%s state: exit %d %q", a, got.code, got.stderr)
		}
		if a == "create" {
			rows := lines[struct {
				ID string `json:"id"`
				Revision uint64 `json:"revision"`
			}](t, got.stdout)
			if len(rows) != 1 || rows[0].ID == "" || rows[0].Revision != 0 {
				t.Fatalf("unexpected new session: %s", got.stdout)
			}
			id := "-session-id=" + rows[0].ID
			const endpoint = "https://127.0.0.1:9/v1/chat/completions"
			args := []string{"sessions", "provider", state, id, "-expected-revision=0", "-no-history",
				"-endpoint=" + endpoint, "-model=fixture", "-max-completion-tokens=40",
				"-token-env=PA_COMPILED_QA_NO_CREDENTIAL_7ED12"}
			reply := executeReviewWithStdin(t, "\"Explicit fixture 仓颉\\r\\n\"\r\nsend not-this-preview\n", args...)
			bubbles := lines[sessionProviderWire](t, reply.stdout)
			if reply.code != 2 || len(bubbles) != 1 || bubbles[0].Kind != "preview" || bubbles[0].Preview == nil ||
				bubbles[0].Confirm != "send "+bubbles[0].Preview.Seal ||
				bubbles[0].Preview.Seal == "" || bubbles[0].Preview.Plan.SessionID != rows[0].ID ||
				bubbles[0].Preview.Plan.Expected != 0 || !bubbles[0].Preview.Plan.History.NoHistory ||
				bubbles[0].Preview.Plan.Target.Endpoint != endpoint || bubbles[0].Preview.Plan.Target.Model != "fixture" ||
				bubbles[0].Preview.Plan.Target.MaxCompletionTokens != 40 ||
				bubbles[0].Preview.Plan.UserText != "Explicit fixture 仓颉\r\n" || len(bubbles[0].Preview.Turns) != 0 ||
				bytes.Contains(reply.stdout, []byte("PA_COMPILED_QA")) ||
				bytes.Contains(reply.stderr, []byte("credential unavailable")) ||
				bytes.Contains(reply.stderr, []byte("not-this-preview")) ||
				bytes.Contains(reply.stderr, []byte(dir)) {
				t.Fatalf("unconfirmed provider command did not stop at exact visible preview: exit %d %q %q", reply.code, reply.stdout, reply.stderr)
			}
			bad := append([]string(nil), args...)
			for i, option := range bad {
				if strings.HasPrefix(option, "-endpoint=") {
					bad[i] = "-endpoint=http://127.0.0.1:9/v1/chat/completions"
				}
			}
			reply = executeReviewWithStdin(t, "\"should not be previewed\"\n", bad...)
			if reply.code != 2 || len(reply.stdout) != 0 {
				t.Fatalf("non-HTTPS route reached dialogue: %+v", reply)
			}
			status := execute(t, "pa", "sessions", "-action=read", state, id)
			pages := lines[struct{
				Session struct { ID string `json:"id"`; Revision uint64 `json:"revision"` } `json:"session"`
				Turns []any `json:"turns"`
				Next uint64 `json:"next"`
				More bool `json:"more"`
			}](t, status.stdout)
			if status.code != 0 || len(pages) != 1 || pages[0].Session.Revision != 0 || len(pages[0].Turns) != 0 {
				t.Fatalf("denied provider command wrote a session turn: %+v", status)
			}
		}
	}
}
