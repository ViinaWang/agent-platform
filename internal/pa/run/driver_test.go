package run

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ViinaWang/agent-platform/internal/contract"
)

type hostFunc func(context.Context, Proposal) (Decision, error)

func (h hostFunc) Propose(ctx context.Context, p Proposal) (Decision, error) { return h(ctx, p) }

type providerFunc func(context.Context) (io.ReadCloser, error)

func (p providerFunc) Open(ctx context.Context) (io.ReadCloser, error) { return p(ctx) }

const demoProposal = "{\"seq\":2,\"type\":\"proposal\",\"path\":\"docs/guide.md\",\"replacement\":\"replace\\n\"}\n"
const demoDelta = "{\"seq\":1,\"type\":\"delta\",\"text\":\"你好\"}\n"
const demoStop = "{\"seq\":3,\"type\":\"stop\"}\n"

func TestProviderFragmentsAndHostDecisions(t *testing.T) {
	for _, decision := range []Decision{Approve, Reject, Suspend} {
		t.Run(string(decision), func(t *testing.T) {
			wire := demoDelta + demoProposal + demoStop + "discarded after stop"
			var scripted ScriptedProvider
			for i := range len(wire) {
				scripted.Fragments = append(scripted.Fragments, wire[i:i+1])
			}
			var proposals []Proposal
			var events []contract.Kind
			outcome, err := ExecuteProvider(t.Context(), "run", scripted,
				hostFunc(func(_ context.Context, p Proposal) (Decision, error) {
					proposals = append(proposals, p)
					return decision, nil
				}),
				func(e contract.Event) error {
					if e.Kind == contract.Delta && e.Text != "你好" {
						t.Fatalf("UTF-8 fragments corrupted: %q", e.Text)
					}
					events = append(events, e.Kind)
					return nil
				},
			)
			wantEvents := []contract.Kind{contract.Started, contract.Delta}
			wantPhase, wantFrame := Finished, uint64(3)
			if decision == Suspend {
				wantPhase, wantFrame = Suspended, 2
			} else {
				wantEvents = append(wantEvents, contract.Completed)
			}
			if err != nil || outcome != (Result{wantPhase, decision, wantFrame}) {
				t.Fatalf("outcome=%+v, err=%v", outcome, err)
			}
			if !reflect.DeepEqual(proposals, []Proposal{{"run", 2, "docs/guide.md", "replace\n"}}) ||
				!reflect.DeepEqual(events, wantEvents) {
				t.Fatalf("proposals %+v; events %v", proposals, events)
			}
		})
	}
}

func TestInvalidProviderOutputFailsClosed(t *testing.T) {
	tests := []struct {
		name, suffix string
		wantErr      error
		wantCalls    int
	}{
		{"duplicate proposal", demoProposal + demoProposal + demoStop, ErrInvalidFrame, 1},
		{"sequence gap", demoStop, ErrInvalidFrame, 0},
		{"malformed", "not-json\n", ErrInvalidFrame, 0},
		{"missing stop", demoProposal, ErrMissingTerminal, 1},
		{"traversal", strings.Replace(demoProposal, "docs/guide.md", "../outside", 1), ErrInvalidFrame, 0},
		{"volume path", strings.Replace(demoProposal, "docs/guide.md", "C:outside", 1), ErrInvalidFrame, 0},
		{"explicit provider error", "{\"seq\":2,\"type\":\"error\"}\n", ErrProviderFailed, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls, terminals := 0, 0
			outcome, err := ExecuteProvider(t.Context(), "run", ScriptedProvider{[]string{demoDelta, tc.suffix}},
				hostFunc(func(context.Context, Proposal) (Decision, error) {
					calls++
					return Approve, nil
				}),
				func(e contract.Event) error {
					if e.Kind.Terminal() {
						terminals++
					}
					return nil
				},
			)
			if outcome.Phase != Failed || !errors.Is(err, tc.wantErr) || calls != tc.wantCalls || terminals != 1 {
				t.Fatalf("outcome=%+v err=%v calls=%d terminals=%d", outcome, err, calls, terminals)
			}
		})
	}
}

func TestProviderRequiresHost(t *testing.T) {
	outcome, err := ExecuteProvider(t.Context(), "run", ScriptedProvider{[]string{demoDelta, demoProposal}}, nil,
		func(contract.Event) error { return nil })
	if outcome.Phase != Failed || !errors.Is(err, ErrHostRequired) {
		t.Fatalf("got %+v and %v", outcome, err)
	}
}

func TestLateProposalAfterStopNeverReachesHost(t *testing.T) {
	script := ScriptedProvider{[]string{demoDelta, "{\"seq\":2,\"type\":\"stop\"}\n" + demoProposal}}
	outcome, err := ExecuteProvider(t.Context(), "run", script,
		hostFunc(func(context.Context, Proposal) (Decision, error) { t.Fatal("late proposal"); return "", nil }),
		func(contract.Event) error { return nil })
	if outcome.Phase != Finished || err != nil {
		t.Fatalf("got %+v and %v", outcome, err)
	}
}

type blockedStream struct {
	*io.PipeReader
	started   chan struct{}
	startOnce sync.Once
}

func (s *blockedStream) Read(p []byte) (int, error) {
	s.startOnce.Do(func() { close(s.started) })
	return s.PipeReader.Read(p)
}

func TestCancellationUnblocksProviderRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	defer w.Close()
	body := &blockedStream{PipeReader: r, started: make(chan struct{})}
	done := make(chan error, 1)
	var kinds []contract.Kind
	go func() {
		_, err := ExecuteProvider(ctx, "run", providerFunc(func(context.Context) (io.ReadCloser, error) {
			return body, nil
		}), nil, func(e contract.Event) error {
			kinds = append(kinds, e.Kind)
			return nil
		})
		done <- err
	}()
	select {
	case <-body.started:
		cancel()
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not start")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(kinds, []contract.Kind{contract.Started, contract.Canceled}) {
			t.Fatalf("events=%v err=%v", kinds, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not unwind on cancellation")
	}
}

func TestCancellationWinsOverCompletedHostDecision(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	outcome, err := ExecuteProvider(ctx, "run", ScriptedProvider{[]string{demoDelta, demoProposal, demoStop}},
		hostFunc(func(context.Context, Proposal) (Decision, error) {
			cancel()
			return Approve, nil
		}),
		func(contract.Event) error { return nil },
	)
	if outcome.Phase != Cancelled || outcome.LastDecision != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %+v and %v", outcome, err)
	}
}

func TestBrokenProviderSinkIsNotRetried(t *testing.T) {
	script := ScriptedProvider{[]string{demoDelta, demoProposal, demoStop}}
	broken := errors.New("failed delivery")
	calls := 0
	outcome, err := ExecuteProvider(t.Context(), "run", script, nil, func(e contract.Event) error {
		calls++
		if e.Kind == contract.Delta {
			return broken
		}
		return nil
	})
	if outcome.Phase != Failed || !errors.Is(err, broken) || calls != 2 {
		t.Fatalf("got %+v and %v (%d writes)", outcome, err, calls)
	}
}
