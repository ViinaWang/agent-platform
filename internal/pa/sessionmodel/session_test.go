package sessionmodel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/provider/openaichat"
	"github.com/ViinaWang/agent-platform/internal/pa/run"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionstore"
)

const sid contracts.SessionID = "fixture-session"

type memoryStore struct {
	turns       []contracts.Turn
	commitCalls int
	commitErr   error
}

func saved(rev int, user, answer string) contracts.Turn {
	return contracts.Turn{SessionID: sid, Revision: contracts.Revision(rev),
		UserText: user, AssistantText: answer, ReviewReceiptRef: "never included"}
}

func (s *memoryStore) Read(ctx context.Context, id contracts.SessionID, after contracts.Revision, limit int) (contracts.TurnPage, error) {
	if err := ctx.Err(); err != nil {
		return contracts.TurnPage{}, err
	}
	if id != sid {
		return contracts.TurnPage{}, sessionstore.ErrNotFound
	}
	if int(after) > len(s.turns) || limit < 1 {
		return contracts.TurnPage{}, sessionstore.ErrInvalid
	}
	current := len(s.turns)
	end := min(int(after)+limit, current)
	page := contracts.TurnPage{
		Session: contracts.Session{ID: id, Revision: contracts.Revision(current)},
		Turns: append([]contracts.Turn(nil), s.turns[int(after):end]...), More: end < current,
	}
	if page.More {
		page.Next = contracts.Revision(end)
	}
	return page, nil
}

func (s *memoryStore) CommitText(ctx context.Context, id contracts.SessionID, expected contracts.Revision, op contracts.OperationID,
	user, assistant string) (contracts.Turn, error) {
	s.commitCalls++
	if s.commitErr != nil {
		return contracts.Turn{}, s.commitErr
	}
	if err := ctx.Err(); err != nil {
		return contracts.Turn{}, err
	}
	if id != sid || int(expected) != len(s.turns) {
		return contracts.Turn{}, sessionstore.ErrConflict
	}
	v := contracts.Turn{SessionID: id, Revision: expected + 1, OperationID: op,
		UserText: user, AssistantText: assistant}
	s.turns = append(s.turns, v)
	return v, nil
}

func fixturePlan() Plan {
	return Plan{SessionID: sid, Expected: 2, History: HistoryRange{First: 2, Last: 2},
		Target: Target{Endpoint: "https://no-model-traffic.example.invalid/v1/chat/completions", Model: "fixture-model", MaxCompletionTokens: 64},
		UserText: "New user 仓颉\r\n"}
}

func fixtureStore() *memoryStore {
	return &memoryStore{turns: []contracts.Turn{saved(1, "unselected prompt", "unselected response"),
		saved(2, "selected prompt 仓颉\r\n", "selected answer")}}
}

func testFrames(deltas []string, terminal bool) run.Provider {
	frames := make([]string, 0, len(deltas)+1)
	for i, text := range deltas {
		line, _ := json.Marshal(map[string]any{"seq": i + 1, "type": "delta", "text": text})
		frames = append(frames, string(line)+"\n")
	}
	if terminal {
		frames = append(frames, fmt.Sprintf("{\"seq\":%d,\"type\":\"stop\"}\n", len(deltas)+1))
	}
	return run.ScriptedProvider{Fragments: frames}
}

func fixtureHost(store *memoryStore, build func(openaichat.ConversationConfig) (run.Provider, error)) *Host {
	h := New(store, nil)
	h.build = build
	return h
}

func prepareFixture(t *testing.T, h *Host, plan Plan) Preview {
	t.Helper()
	p, err := h.Prepare(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func confirm(p Preview) Consent { return Consent{AllowSend: true, Seal: p.View().Seal} }

func TestOnlyExactPreviewCanBeSentAndCompleteTextOnlyCanCommit(t *testing.T) {
	s := fixtureStore()
	plan := fixturePlan()
	calls, credentials := 0, 0
	h := fixtureHost(s, func(cfg openaichat.ConversationConfig) (run.Provider, error) {
		calls++
		want := openaichat.HistoryPair{UserText: s.turns[1].UserText, AssistantText: s.turns[1].AssistantText}
		if cfg.Endpoint != plan.Target.Endpoint || cfg.Model != plan.Target.Model || cfg.Prompt != plan.UserText ||
			cfg.Token != "fixture-only" || len(cfg.History) != 1 || cfg.History[0] != want || cfg.MaxCompletionTokens != 64 {
			t.Fatal("built request differed from the exact authorized local preview")
		}
		return testFrames([]string{"complete ", "answer 仓颉"}, true), nil
	})
	h.credential = func(_ context.Context, target Target) (string, error) {
		credentials++
		if target != plan.Target {
			t.Fatal("retrieved credentials for the wrong visible route")
		}
		return "fixture-only", nil
	}

	ctx := t.Context()
	preview := prepareFixture(t, h, plan)
	copyOfView := preview.View()
	if copyOfView.Plan != plan || len(copyOfView.Turns) != 1 || copyOfView.Turns[0].Revision != 2 {
		t.Fatalf("unexpected preview %+v", copyOfView)
	}
	copyOfView.Plan.Target.Endpoint = "not approved"
	copyOfView.Turns[0].UserText = "not approved"
	if _, err := h.Send(ctx, preview, Consent{Seal: preview.View().Seal}, nil); !errors.Is(err, ErrConsent) {
		t.Fatalf("send without opt-in succeeded: %v", err)
	}
	if _, err := h.Send(ctx, preview, Consent{AllowSend: true, Seal: "not this preview"}, nil); !errors.Is(err, ErrConsent) {
		t.Fatalf("different preview sent: %v", err)
	}
	other := New(s, nil)
	if _, err := other.Send(ctx, preview, confirm(preview), nil); !errors.Is(err, ErrConsent) {
		t.Fatalf("another host reused a preview: %v", err)
	}
	if calls != 0 || credentials != 0 || s.commitCalls != 0 {
		t.Fatal("preparation or failed authorization contacted provider or wrote a turn")
	}
	var streamed strings.Builder
	completed, err := h.Send(ctx, preview, confirm(preview), func(text string) error {
		streamed.WriteString(text)
		return nil
	})
	if err != nil || completed.View().AssistantText != "complete answer 仓颉" ||
		streamed.String() != completed.View().AssistantText || completed.View().OperationID == "" ||
		calls != 1 || credentials != 1 || s.commitCalls != 0 {
		t.Fatalf("complete send did not produce only ephemeral exact text: %v", err)
	}
	alias := preview
	if _, err := h.Send(ctx, alias, confirm(alias), nil); !errors.Is(err, ErrUsed) {
		t.Fatalf("copied preview allowed repeated request: %v", err)
	}
	if _, err := h.Commit(ctx, completed, false); !errors.Is(err, ErrCommit) || s.commitCalls != 0 {
		t.Fatalf("did not require separate explicit commit: %v", err)
	}
	recorded, err := h.Commit(ctx, completed, true)
	if err != nil || recorded.Revision != 3 || recorded.OperationID != completed.View().OperationID ||
		recorded.UserText != plan.UserText || recorded.AssistantText != "complete answer 仓颉" ||
		recorded.ReviewReceiptRef != "" || s.commitCalls != 1 {
		t.Fatalf("wrong text-only commit: %+v (%v)", recorded, err)
	}
	if _, err := h.Commit(ctx, completed, true); !errors.Is(err, ErrUsed) || s.commitCalls != 1 || calls != 1 {
		t.Fatalf("duplicate commit re-opened provider or store: %v", err)
	}
}

func TestEmptyHistoryMustBeExplicitAndTranscriptMustStayBounded(t *testing.T) {
	s := fixtureStore()
	h := fixtureHost(s, func(cfg openaichat.ConversationConfig) (run.Provider, error) {
		if len(cfg.History) != 0 {
			t.Fatal("explicit empty selected history leaked a saved turn")
		}
		return testFrames([]string{"reply"}, true), nil
	})
	plan := fixturePlan()
	plan.History = HistoryRange{}
	if _, err := h.Prepare(t.Context(), plan); !errors.Is(err, ErrPlan) {
		t.Fatalf("implicit history policy accepted: %v", err)
	}
	plan.History.NoHistory = true
	p := prepareFixture(t, h, plan)
	if len(p.View().Turns) != 0 {
		t.Fatal("empty preview still displayed history")
	}
	if _, err := h.Send(t.Context(), p, confirm(p), nil); err != nil {
		t.Fatal(err)
	}
	plan.History = HistoryRange{First: 2, Last: 2}
	plan.UserText = strings.Repeat("p", MaxInputBytes)
	if _, err := h.Prepare(t.Context(), plan); !errors.Is(err, ErrPlan) {
		t.Fatalf("potentially clipped transcript allowed: %v", err)
	}
	plan.UserText = "valid"
	plan.Target.Endpoint = "http://never-contact.example.invalid/v1/chat/completions"
	if _, err := h.Prepare(t.Context(), plan); !errors.Is(err, ErrPlan) {
		t.Fatalf("insecure unconfirmed route accepted: %v", err)
	}
}

func TestSessionSnapshotStaleBeforeSendAfterSendAndBeforeCommit(t *testing.T) {
	for _, stage := range []string{"before-send", "after-send", "before-commit", "commit-cas"} {
		t.Run(stage, func(t *testing.T) {
			s := fixtureStore()
			calls := 0
			h := fixtureHost(s, func(openaichat.ConversationConfig) (run.Provider, error) {
				calls++
				return testFrames([]string{"ephemeral"}, true), nil
			})
			p := prepareFixture(t, h, fixturePlan())
			if stage == "before-send" {
				s.turns[1].AssistantText = "same revision, changed selected content"
			}
			completed, err := h.Send(t.Context(), p, confirm(p), func(string) error {
				if stage == "after-send" {
					s.turns = append(s.turns, saved(3, "later", "turn"))
				}
				return nil
			})
			switch stage {
			case "before-send", "after-send":
				want := 0
				if stage == "after-send" {
					want = 1
				}
				if !errors.Is(err, ErrStale) || completed.state != nil || calls != want || s.commitCalls != 0 {
					t.Fatalf("stale send result: calls=%d writes=%d err=%v", calls, s.commitCalls, err)
				}
			case "before-commit", "commit-cas":
				if err != nil {
					t.Fatal(err)
				}
				want := 0
				if stage == "before-commit" {
					s.turns = append(s.turns, saved(3, "later", "turn"))
				} else {
					s.commitErr, want = sessionstore.ErrConflict, 1
				}
				if _, err := h.Commit(t.Context(), completed, true); !errors.Is(err, ErrStale) || s.commitCalls != want || calls != 1 {
					t.Fatalf("stale local commit used writes=%d requests=%d: %v", s.commitCalls, calls, err)
				}
			}
		})
	}
}

func TestOnlyFinishedSafeProviderTextIsCommittable(t *testing.T) {
	tests := map[string]run.Provider{
		"missing terminal": testFrames([]string{"partial"}, false),
		"blank completion": testFrames([]string{" \n"}, true),
		"invisible control": testFrames([]string{"never display\u202E"}, true),
		"no tool route": run.ScriptedProvider{Fragments: []string{
			"{\"seq\":1,\"type\":\"proposal\",\"path\":\"ordinary.txt\",\"replacement\":\"no tool can run\"}\n",
		}},
	}
	var oversized []string
	for i := 0; i < 5; i++ {
		oversized = append(oversized, strings.Repeat("p", 8192))
	}
	tests["oversized"] = testFrames(oversized, true)
	for name, provider := range tests {
		t.Run(name, func(t *testing.T) {
			s := fixtureStore()
			calls, shown := 0, 0
			h := fixtureHost(s, func(openaichat.ConversationConfig) (run.Provider, error) {
				calls++
				return provider, nil
			})
			p := prepareFixture(t, h, fixturePlan())
			v, err := h.Send(t.Context(), p, confirm(p), func(delta string) error {
				shown += len(delta)
				return nil
			})
			if err == nil || v.state != nil || calls != 1 || s.commitCalls != 0 ||
				(name == "invisible control" && shown != 0) || shown > MaxResponseBytes {
				t.Fatalf("invalid response committable or unsafe: %v, shown %d", err, shown)
			}
			if _, err := h.Send(t.Context(), p, confirm(p), nil); !errors.Is(err, ErrUsed) || calls != 1 {
				t.Fatalf("failed response triggered a retry: %v", err)
			}
		})
	}
}

func TestCancelFailureAndUnconfirmedCommitHaveNoAutomaticRetries(t *testing.T) {
	s := fixtureStore()
	h := fixtureHost(s, func(openaichat.ConversationConfig) (run.Provider, error) {
		return testFrames([]string{"first", "second"}, true), nil
	})
	p := prepareFixture(t, h, fixturePlan())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	v, err := h.Send(ctx, p, confirm(p), func(string) error { cancel(); return nil })
	if !errors.Is(err, context.Canceled) || v.state != nil || s.commitCalls != 0 {
		t.Fatalf("canceled response gave an outcome to commit: %v", err)
	}
	if _, err := h.Send(t.Context(), p, confirm(p), nil); !errors.Is(err, ErrUsed) {
		t.Fatalf("canceled request resumed: %v", err)
	}

	h.credential = func(context.Context, Target) (string, error) {
		return "", errors.New("private configuration details")
	}
	p = prepareFixture(t, h, fixturePlan())
	if _, err := h.Send(t.Context(), p, confirm(p), nil); !errors.Is(err, ErrCredential) ||
		strings.Contains(err.Error(), "private") {
		t.Fatalf("credential error was not neutral: %v", err)
	}

	h.credential = nil
	p = prepareFixture(t, h, fixturePlan())
	v, err = h.Send(t.Context(), p, confirm(p), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.commitErr = sessionstore.ErrCommitUnknown
	if _, err := h.Commit(t.Context(), v, true); !errors.Is(err, sessionstore.ErrCommitUnknown) ||
		s.commitCalls != 1 || v.View().OperationID == "" {
		t.Fatalf("unknown write outcome lost its read-only reconciliation key: %v", err)
	}
	if _, err := h.Commit(t.Context(), v, true); !errors.Is(err, ErrUsed) || s.commitCalls != 1 {
		t.Fatalf("uncertain write was retried: %v", err)
	}
}
