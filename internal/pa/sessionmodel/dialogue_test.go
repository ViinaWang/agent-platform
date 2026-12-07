package sessionmodel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/provider/openaichat"
	"github.com/ViinaWang/agent-platform/internal/pa/run"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionclient"
)

// This deterministic operator stands in for separate input frames. Production
// code never generates confirmations or loops back its own output.
type dialogueOperator struct {
	input bytes.Buffer
	notices []DialogueNotice
	onNotice func(DialogueNotice) (string, error)
}

func (v *dialogueOperator) Read(p []byte) (int, error) { return v.input.Read(p) }
func (v *dialogueOperator) Write(p []byte) (int, error) {
	var notice DialogueNotice
	if err := json.Unmarshal(p, &notice); err != nil {
		return 0, err
	}
	v.notices = append(v.notices, notice)
	if v.onNotice == nil {
		return len(p), nil
	}
	frame, err := v.onNotice(notice)
	if err != nil {
		return 0, err
	}
	if frame != "" {
		v.input.WriteString(frame + "\n")
	}
	return len(p), nil
}

func newDialogueFixture(t *testing.T) (sessionclient.Client, string, Plan) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "trusted private state")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	c, err := sessionclient.Select(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, err := c.Create(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p := Plan{SessionID: s.ID, Expected: s.Revision, History: HistoryRange{NoHistory: true},
		Target: Target{Endpoint: "https://127.0.0.1:9/v1/chat/completions", Model: "fake-provider", MaxCompletionTokens: 40}}
	return c, dir, p
}

func TestDialogueRealSQLiteAndFakeProviderRequireTwoIndependentConfirmations(t *testing.T) {
	c, dir, plan := newDialogueFixture(t)
	const firstPrompt = "saved fixture prompt"
	first, err := c.CommitMock(t.Context(), plan.SessionID, 0, sessionclient.NewOperationID(), firstPrompt, true)
	if err != nil {
		t.Fatal(err)
	}
	plan.Expected, plan.History = first.Revision, HistoryRange{First: 1, Last: 1}
	const human, answer, token = "Exact new prompt 仓颉\r\n", "Exact completed answer 仓颉", "TEST_FAKE_AUTH_ONLY"
	contact, credentials := 0, 0
	h := New(c, func(context.Context, Target) (string, error) { credentials++; return token, nil })
	h.build = func(config openaichat.ConversationConfig) (run.Provider, error) {
		contact++
		if config.Prompt != human || config.Token != token || config.Endpoint != plan.Target.Endpoint ||
			len(config.History) != 1 || config.History[0].UserText != firstPrompt ||
			config.History[0].AssistantText != sessionclient.MockResponse {
			t.Fatal("the bound outgoing text or route did not match the visible preview")
		}
		return testFrames([]string{"Exact completed ", "answer 仓颉"}, true), nil
	}
	var op contracts.OperationID
	var dialogue dialogueOperator
	dialogue.input.WriteString("\"Exact new prompt 仓颉\\r\\n\"\r\n")
	dialogue.onNotice = func(n DialogueNotice) (string, error) {
		if b, _ := json.Marshal(n); bytes.Contains(b, []byte(token)) {
			t.Fatal("credential appeared in dialogue")
		}
		switch n.Kind {
		case "preview":
			if n.Preview == nil || n.Preview.Plan.UserText != human || n.Preview.Plan.Target != plan.Target ||
				len(n.Preview.Turns) != 1 || n.Preview.Turns[0].UserText != firstPrompt ||
				contact != 0 || credentials != 0 {
				t.Fatal("visible preview did not precede any auth or provider action")
			}
			return n.Confirm, nil
		case "completion":
			read, err := c.Read(t.Context(), plan.SessionID, 0, 8)
			if err != nil || read.Session.Revision != 1 || len(read.Turns) != 1 ||
				n.Completion == nil || n.Completion.AssistantText != answer || n.Completion.OperationID == "" ||
				contact != 1 || credentials != 1 {
				t.Fatalf("provider replied, but no stored turn should exist yet: %+v (%v)", read, err)
			}
			op = n.Completion.OperationID
			return n.Confirm, nil
		case "committed":
			if n.Turn == nil || n.Turn.OperationID != op || n.Turn.Revision != 2 {
				t.Fatal("wrong local receipt")
			}
		default:
			t.Fatalf("unexpected dialogue output: %q", n.Kind)
		}
		return "", nil
	}
	if err := h.Dialogue(t.Context(), plan, &dialogue, &dialogue); err != nil || len(dialogue.notices) != 3 {
		t.Fatalf("expected one complete operator dialogue: %v", err)
	}
	fresh, err := sessionclient.Select(dir)
	if err != nil {
		t.Fatal(err)
	}
	turn, err := fresh.Lookup(t.Context(), plan.SessionID, op)
	if err != nil || turn.SessionID != plan.SessionID || turn.Revision != 2 || turn.UserText != human ||
		turn.AssistantText != answer || turn.ReviewReceiptRef != "" {
		t.Fatalf("reopened SQLite lacked only the exact committed user/assistant text: %+v, %v", turn, err)
	}
}

func TestDialogueNoEgressWithoutDeliveredPreviewAndNoCommitWithoutDeliveredCompletion(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
		calls int
	}{
		{"no confirmation", ErrDialogue, 0}, {"wrong seal", ErrConsent, 0}, {"preview delivery failure", ErrDelivery, 0},
		{"completion delivery failure", ErrDelivery, 1}, {"wrong operation", ErrCommit, 1},
		{"commit receipt delivery failure", ErrCommitReport, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, plan := newDialogueFixture(t)
			calls, auth := 0, 0
			h := New(c, func(context.Context, Target) (string, error) { auth++; return "fake", nil })
			h.build = func(openaichat.ConversationConfig) (run.Provider, error) {
				calls++
				return testFrames([]string{"fake complete text"}, true), nil
			}
			var op contracts.OperationID
			d := dialogueOperator{}
			d.input.WriteString("\"explicit test prompt\"\n")
			d.onNotice = func(n DialogueNotice) (string, error) {
				switch n.Kind {
				case "preview":
					switch tc.name {
					case "no confirmation":
						return "", nil
					case "wrong seal":
						return "send guessed", nil
					case "preview delivery failure":
						// Simulate a sink that queued an input response but then
						// failed to deliver the entire visible preview.
						d.input.WriteString(n.Confirm + "\n")
						return "", io.ErrClosedPipe
					}
					return n.Confirm, nil
				case "completion":
					op = n.Completion.OperationID
					switch tc.name {
					case "completion delivery failure":
						d.input.WriteString(n.Confirm + "\n")
						return "", io.ErrClosedPipe
					case "wrong operation":
						return "commit guessed", nil
					}
					return n.Confirm, nil
				case "committed":
					return "", io.ErrClosedPipe
				}
				return "", nil
			}
			got := h.Dialogue(t.Context(), plan, &d, &d)
			if !errors.Is(got, tc.want) || calls != tc.calls || auth != tc.calls {
				t.Fatalf("unsafe or unexpected phase: egress=%d auth=%d err=%v", calls, auth, got)
			}
			current, err := c.Read(t.Context(), plan.SessionID, 0, 1)
			wantRevision := contracts.Revision(0)
			if tc.name == "commit receipt delivery failure" {
				wantRevision = 1
				got, err := c.Lookup(t.Context(), plan.SessionID, op)
				if err != nil || got.OperationID != op {
					t.Fatalf("could not reconcile declined receipt without retry: %+v (%v)", got, err)
				}
			}
			if err != nil || current.Session.Revision != wantRevision {
				t.Fatalf("wrong local effect for %q: %+v (%v)", tc.name, current, err)
			}
		})
	}
}

func TestDialogueExactInputFramingAndFreshnessAfterCredentialLookup(t *testing.T) {
	c, _, plan := newDialogueFixture(t)
	auth, provider := 0, 0
	h := New(c, func(ctx context.Context, _ Target) (string, error) {
		auth++
		_, err := c.CommitMock(ctx, plan.SessionID, 0, sessionclient.NewOperationID(), "separate local turn", true)
		return "fake credential", err
	})
	h.build = func(openaichat.ConversationConfig) (run.Provider, error) {
		provider++
		return testFrames([]string{"must not send when stale"}, true), nil
	}
	for _, malformed := range []string{"null\n", "\"wrong\" extra\n", "\"unterminated\n",
		strings.Repeat("b", maxQuotedPrompt+2) + "\n"} {
		var output bytes.Buffer
		if err := h.Dialogue(t.Context(), plan, strings.NewReader(malformed), &output); !errors.Is(err, ErrDialogue) || output.Len() != 0 {
			t.Fatalf("invalid input reached preview: %v", err)
		}
	}
	d := dialogueOperator{}
	d.input.WriteString("\"draft\"\n")
	d.onNotice = func(n DialogueNotice) (string, error) { return n.Confirm, nil }
	if err := h.Dialogue(t.Context(), plan, &d, &d); !errors.Is(err, ErrStale) ||
		auth != 1 || provider != 0 || len(d.notices) != 1 {
		t.Fatalf("revision change during auth crossed send gate: auth=%d requests=%d %v", auth, provider, err)
	}
}
