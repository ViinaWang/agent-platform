package team

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

type workerFunc func(context.Context, childInput) (string, error)

func (f workerFunc) review(ctx context.Context, input childInput) (string, error) {
	return f(ctx, input)
}

type contextKey uint8

func TestFixedWorkersIsolatedAndAggregatedInCanonicalOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), contextKey(1), "not child data"), 5*time.Second)
	defer cancel()
	copyDone := make(chan struct{})
	seen := make(chan childInput, 2)
	copies := 0
	r, err := run(ctx, Permit{Roles: []Role{Copy, Structure}, MaxChildren: 2, WorkBudget: 2}, func() worker {
		copies++
		return workerFunc(func(ctx context.Context, in childInput) (string, error) {
			if ctx.Value(contextKey(1)) != nil {
				return "", errors.New("parent value leaked")
			}
			seen <- in
			if in.role == Copy {
				close(copyDone)
			} else {
				select {
				case <-copyDone:
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}
			return in.text, nil
		})
	})
	if err != nil || copies != 2 || r.Parent.State != Completed || r.MaxDepth != 1 || r.Reserved != 2 {
		t.Fatalf("report=%+v copies=%d err=%v", r, copies, err)
	}
	inputs := map[Role]string{}
	for range 2 {
		in := <-seen
		inputs[in.role] = in.text
	}
	if !reflect.DeepEqual(inputs, map[Role]string{Structure: heading, Copy: copyLine}) {
		t.Fatalf("child inputs: %v", inputs)
	}
	if r.Draft == nil || *r.Draft != (Draft{Path: Path, Replacement: Text}) || len(r.Children) != 2 ||
		r.Children[0].Role != Structure || r.Children[1].Role != Copy {
		t.Fatalf("unexpected aggregates: %+v", r)
	}
	for _, n := range r.Children {
		if n.State != Completed || n.Depth != 1 || n.ParentID != ParentID || n.ID != ParentID+"/"+string(n.Role) {
			t.Fatalf("invalid child: %+v", n)
		}
	}
}

func TestDeniedPlanStartsNoWorkers(t *testing.T) {
	tests := []struct {
		permit Permit
		want   error
	}{
		{Permit{[]Role{Copy, Structure}, 1, 2}, ErrLimit},
		{Permit{[]Role{Copy, Structure}, 2, 1}, ErrLimit},
		{Permit{[]Role{Copy, Copy}, 2, 2}, ErrScope},
		{Permit{[]Role{"recursive"}, 2, 2}, ErrScope},
		{Permit{nil, 2, 2}, ErrScope},
		{Permit{[]Role{Copy}, 3, 2}, ErrLimit},
		{Permit{[]Role{Copy}, 2, 3}, ErrLimit},
	}
	for _, tc := range tests {
		r, err := run(t.Context(), tc.permit, func() worker {
			t.Fatal("worker started without authorization")
			return nil
		})
		if !errors.Is(err, tc.want) || r.Parent.State != Denied || len(r.Children) != 0 || r.Reserved != 0 || r.Draft != nil {
			t.Fatalf("permit=%+v report=%+v, err=%v", tc.permit, r, err)
		}
	}
}

func TestIncompleteOrInvalidFindingsCannotDraft(t *testing.T) {
	r, err := Run(t.Context(), Permit{[]Role{Structure}, 1, 1})
	if err != nil || r.Parent.State != Partial || len(r.Children) != 1 || r.Draft != nil {
		t.Fatalf("partial: %+v, err=%v", r, err)
	}
	r, err = run(t.Context(), ReviewPermit(), func() worker {
		return workerFunc(func(context.Context, childInput) (string, error) { return "untrusted drift", nil })
	})
	if !errors.Is(err, ErrFinding) || r.Parent.State != Failed || r.Draft != nil {
		t.Fatalf("mismatch: %+v, err=%v", r, err)
	}
}

func TestParentCancellationPropagatesToEveryChild(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{}, 2)
	out := make(chan Report, 1)
	errs := make(chan error, 1)
	go func() {
		r, err := run(ctx, ReviewPermit(), func() worker {
			return workerFunc(func(ctx context.Context, _ childInput) (string, error) {
				started <- struct{}{}
				<-ctx.Done()
				return "", ctx.Err()
			})
		})
		out <- r
		errs <- err
	}()
	deadline := time.After(5 * time.Second)
	for range 2 {
		select {
		case <-started:
		case <-deadline:
			t.Fatal("workers did not start")
		}
	}
	cancel()
	select {
	case r := <-out:
		err := <-errs
		if !errors.Is(err, context.Canceled) || r.Parent.State != Cancelled || r.Draft != nil || len(r.Children) != 2 {
			t.Fatalf("cancelled parent: %+v, err=%v", r, err)
		}
		for _, n := range r.Children {
			if n.State != Cancelled {
				t.Fatalf("uncancelled child: %+v", n)
			}
		}
	case <-deadline:
		t.Fatal("workers did not unwind")
	}
}

func TestCancelledBeforeAdmissionDoesNotReserve(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r, err := run(ctx, ReviewPermit(), func() worker {
		t.Fatal("worker started after cancellation")
		return nil
	})
	if !errors.Is(err, context.Canceled) || r.Parent.State != Cancelled || r.Reserved != 0 || r.Draft != nil {
		t.Fatalf("got %+v and %v", r, err)
	}
}
