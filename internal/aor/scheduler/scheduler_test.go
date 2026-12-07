package scheduler

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestSimulatedIOFreesSlot(t *testing.T) {
	var got []Transition
	err := Demonstrate(context.Background(), 2, func(e Transition) error {
		got = append(got, e)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Transition{
		{1, Runnable}, {2, Runnable},
		{1, Running}, {1, Waiting}, {2, Running}, {2, Waiting},
		{1, Runnable}, {2, Runnable},
		{1, Running}, {1, Completed}, {2, Running}, {2, Completed},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v; want %v", got, want)
	}
}

func TestRejectInvalidTaskCount(t *testing.T) {
	for _, n := range []int{-1, 0, MaxTasks + 1} {
		called := false
		err := Demonstrate(context.Background(), n, func(Transition) error {
			called = true
			return nil
		})
		if err == nil || called {
			t.Fatalf("unexpected admission for %d: emit=%v err=%v", n, called, err)
		}
	}
}

func TestCancellationBetweenTransitions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	err := Demonstrate(ctx, 2, func(tr Transition) error {
		calls++
		if tr == (Transition{TaskID: 1, State: Waiting}) {
			cancel()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || calls != 4 {
		t.Fatalf("got %d transitions and %v", calls, err)
	}
}

func TestFaultStopsTransitions(t *testing.T) {
	injected := errors.New("injected sink failure")
	calls := 0
	err := Demonstrate(context.Background(), 2, func(Transition) error {
		calls++
		return injected
	})
	if !errors.Is(err, injected) || calls != 1 {
		t.Fatalf("got %d calls and %v", calls, err)
	}
}
