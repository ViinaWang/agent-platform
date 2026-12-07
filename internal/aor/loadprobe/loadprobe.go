// Package loadprobe models finite offline arrival bursts against the AOR
// kernel. The report uses simulated ticks and never measures wall time.
package loadprobe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ViinaWang/agent-platform/internal/aor/kernel"
)

var ErrUsage = errors.New("expected scenario wait, overload or cancel and task count 100, 1000 or 10000")

type Report struct {
	Version             int    `json:"version"`
	Scenario            string `json:"scenario"`
	Requests            int    `json:"requests"`
	Capacity            int    `json:"capacity"`
	AdmissionAttempts   int    `json:"admission_attempts"`
	Admitted            int    `json:"admitted"`
	BackpressureRetries int    `json:"backpressure_retries"`
	PeakActive          int    `json:"peak_active"`
	Completed           int    `json:"completed"`
	Canceled            int    `json:"canceled"`
	Failed              int    `json:"failed"`
	Dispatches          int    `json:"dispatches"`
	Transitions         int    `json:"transitions"`
	VirtualTicks        int64  `json:"virtual_ticks"`
	TraceSHA256         string `json:"trace_sha256"`
}

type traceRow struct {
	Seq    int          `json:"seq"`
	Tick   int64        `json:"tick"`
	ID     int          `json:"id"`
	State  kernel.State `json:"state"`
	Reason string       `json:"reason"`
}

// Run uses one executor and a bounded number of logical tasks. Overload
// retries the first rejected request after existing live work drains; failed
// admission does not create a kernel task. Cancel is simulated, not a signal.
func Run(ctx context.Context, scenario string, size int) (Report, error) {
	if size != 100 && size != 1000 && size != 10000 {
		return Report{}, ErrUsage
	}
	capacity := size
	switch scenario {
	case "wait", "cancel":
	case "overload":
		capacity /= 10
	default:
		return Report{}, ErrUsage
	}
	k, err := kernel.New(capacity)
	if err != nil {
		return Report{}, err
	}
	r := Report{Version: 1, Scenario: scenario, Requests: size, Capacity: capacity}
	for n := 0; n < size; {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		delay := n%3 + 1
		if scenario == "cancel" {
			delay = 1
			if n >= size/2 {
				delay = 2
			}
		}
		r.AdmissionAttempts++
		id, err := k.Submit(kernel.Program{Delay: delay})
		switch {
		case scenario == "overload" && errors.Is(err, kernel.ErrFull):
			if k.Active() != r.Capacity {
				return Report{}, errors.New("backpressure did not match live capacity")
			}
			r.BackpressureRetries++
			if err := k.Run(ctx); err != nil {
				return Report{}, err
			}
			continue
		case err != nil:
			return Report{}, err
		case id != n+1:
			return Report{}, errors.New("admission changed logical task order")
		}
		n++
		r.Admitted++
		r.PeakActive = max(r.PeakActive, k.Active())
	}

	if scenario == "cancel" {
		if err := cancelAtBoundary(ctx, k, size); err != nil {
			return Report{}, err
		}
	} else if err := k.Run(ctx); err != nil {
		return Report{}, err
	}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	if err := observe(ctx, k, &r); err != nil {
		return Report{}, err
	}
	return r, nil
}

func cancelAtBoundary(ctx context.Context, k *kernel.Kernel, size int) error {
	for range size {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !k.Step() {
			return errors.New("simulation lost a task before its wait")
		}
	}
	if !k.WakeNext() || k.Now() != 1 {
		return errors.New("expected the first wake at virtual tick 1")
	}
	for range size / 2 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !k.Step() {
			return errors.New("first wake did not release half the tasks")
		}
	}
	k.CancelAll()
	if k.Step() || k.WakeNext() {
		return errors.New("cancellation left runnable work or timers")
	}
	return nil
}

func observe(ctx context.Context, k *kernel.Kernel, r *Report) error {
	r.VirtualTicks = k.Now()
	if err := observeTrace(ctx, k.Events(), r); err != nil {
		return err
	}
	if r.Requests != r.Admitted || r.Admitted != k.Count() || k.Active() != 0 ||
		r.AdmissionAttempts != r.Admitted+r.BackpressureRetries ||
		r.Admitted != r.Completed+r.Canceled+r.Failed || r.PeakActive > r.Capacity || r.Failed != 0 {
		return errors.New("load report did not reconcile")
	}
	return nil
}

func observeTrace(ctx context.Context, events []kernel.Event, r *Report) error {
	r.Transitions = len(events)
	started := make([]bool, r.Admitted+1)
	finished := make([]bool, r.Admitted+1)
	next := 1
	var prevTick int64
	digest := sha256.New()
	enc := json.NewEncoder(digest)

	for i, e := range events {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.Seq != i+1 || e.Tick < prevTick || e.ID < 1 || e.ID > r.Admitted || finished[e.ID] {
			return fmt.Errorf("invalid trace event %d", i+1)
		}
		prevTick = e.Tick
		if e.State == kernel.Running {
			r.Dispatches++
			if !started[e.ID] {
				if e.ID != next {
					return fmt.Errorf("non-FIFO first dispatch: got task %d, want task %d", e.ID, next)
				}
				started[e.ID] = true
				next++
			}
		}
		if e.State.Terminal() {
			finished[e.ID] = true
			switch e.State {
			case kernel.Done:
				r.Completed++
			case kernel.Canceled:
				r.Canceled++
			case kernel.Failed:
				r.Failed++
			}
		}
		if err := enc.Encode(traceRow{Seq: e.Seq, Tick: e.Tick, ID: e.ID, State: e.State, Reason: e.Reason}); err != nil {
			return err
		}
	}

	if next != r.Admitted+1 {
		return errors.New("trace is missing first dispatches")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.TraceSHA256 = hex.EncodeToString(digest.Sum(nil))
	return nil
}
