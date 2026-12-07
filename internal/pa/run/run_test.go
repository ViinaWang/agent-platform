package run

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/contract"
)

func TestDemoDeterministic(t *testing.T) {
	if !reflect.DeepEqual(Demo(44).Chunks, Demo(44).Chunks) {
		t.Fatal("same seed changed fixture")
	}
	if reflect.DeepEqual(Demo(44).Chunks, Demo(45).Chunks) {
		t.Fatal("different adjacent seeds did not change fixture")
	}
}

func TestExecute(t *testing.T) {
	testCases := []struct {
		name        string
		cancelAfter int
		injectAt    int
		want        []contract.Kind
	}{
		{"complete", -1, -1, []contract.Kind{contract.Started, contract.Delta, contract.Delta, contract.Delta, contract.Completed}},
		{"cancel before delta", 0, -1, []contract.Kind{contract.Started, contract.Canceled}},
		{"cancel after delta", 1, -1, []contract.Kind{contract.Started, contract.Delta, contract.Canceled}},
		{"inject after delta", -1, 1, []contract.Kind{contract.Started, contract.Delta, contract.Failed}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			injected := errors.New("injected fixture failure")
			script := Demo(0)
			script.Wait = func(_ context.Context, i int) error {
				if i == tc.injectAt {
					return injected
				}
				return nil
			}
			var got []contract.Kind
			err := Execute(ctx, "unit", script, func(e contract.Event) error {
				got = append(got, e.Kind)
				if len(got) == tc.cancelAfter+1 {
					cancel()
				}
				return nil
			})
			switch {
			case tc.cancelAfter >= 0 && !errors.Is(err, context.Canceled):
				t.Fatalf("expected cancellation, got %v", err)
			case tc.injectAt >= 0 && !errors.Is(err, injected):
				t.Fatalf("expected injected failure, got %v", err)
			case tc.cancelAfter < 0 && tc.injectAt < 0 && err != nil:
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSinkFailureStopsDelivery(t *testing.T) {
	broken := errors.New("broken sink")
	calls := 0
	err := Execute(context.Background(), "unit", Demo(0), func(e contract.Event) error {
		calls++
		if e.Kind == contract.Delta {
			return broken
		}
		return nil
	})
	if calls != 2 || !errors.Is(err, broken) {
		t.Fatalf("got calls=%d err=%v", calls, err)
	}
}

func TestCanceledTerminalSinkFailureTakesPrecedence(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	broken := errors.New("broken sink")
	err := Execute(ctx, "unit", Demo(0), func(e contract.Event) error {
		if e.Kind == contract.Canceled {
			return broken
		}
		return nil
	})
	if !errors.Is(err, broken) || errors.Is(err, context.Canceled) {
		t.Fatalf("expected terminal sink failure, got %v", err)
	}
}
