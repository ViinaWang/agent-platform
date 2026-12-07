package loadprobe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/aor/kernel"
)

func TestReportTraceAndAdmissionReconciliation(t *testing.T) {
	reports := make(map[string]Report)
	for _, mode := range []string{"wait", "overload", "cancel"} {
		r, err := Run(context.Background(), mode, 100)
		if err != nil {
			t.Fatal(err)
		}
		reports[mode] = r
		if r.Failed != 0 || r.Requests != r.Admitted || r.Completed+r.Canceled != r.Admitted ||
			r.AdmissionAttempts != r.Admitted+r.BackpressureRetries || r.PeakActive != r.Capacity {
			t.Fatalf("invalid accounting: %+v", r)
		}
		if again, err := Run(context.Background(), mode, 100); err != nil || again != r {
			t.Fatal("non-repeatable report", err)
		}
	}
	if reports["wait"].TraceSHA256 == reports["overload"].TraceSHA256 ||
		reports["wait"].TraceSHA256 == reports["cancel"].TraceSHA256 ||
		reports["overload"].TraceSHA256 == reports["cancel"].TraceSHA256 {
		t.Fatal("distinct schedules had the same trace")
	}

	// Keep the admission and terminal counts right, but make the first
	// dispatch's ID wrong. The probe must catch the ordering defect.
	k, err := kernel.New(2)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := k.Submit(kernel.Program{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := k.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	base := Report{Requests: 2, Admitted: 2, AdmissionAttempts: 2, Capacity: 2, PeakActive: 2}
	r := base
	if err := observe(context.Background(), k, &r); err != nil {
		t.Fatal(err)
	}
	bad := base
	bad.AdmissionAttempts++
	if err := observe(context.Background(), k, &bad); err == nil {
		t.Fatal("accepted unreconciled admission counts")
	}
	bad = base
	events := k.Events()
	for i := range events {
		if events[i].State == kernel.Running {
			events[i].ID = 2
			break
		}
	}
	if err := observeTrace(context.Background(), events, &bad); err == nil || !strings.Contains(err.Error(), "non-FIFO") {
		t.Fatal("missed non-FIFO dispatch", err)
	}
}

func TestExternalContextCancelIsNotSimulatedCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, err := Run(ctx, "cancel", 100)
	if !errors.Is(err, context.Canceled) || r != (Report{}) {
		t.Fatalf("expected canceled context and no partial report, got %+v %v", r, err)
	}
}

func TestV1TraceDigestAndCooperativeCancellation(t *testing.T) {
	trace := []kernel.Event{
		{Seq: 1, ID: 1, State: kernel.Ready, Reason: "admitted"},
		{Seq: 2, ID: 1, State: kernel.Running, Reason: "dispatch"},
		{Seq: 3, ID: 1, State: kernel.Done, Reason: "completed"},
	}
	const jsonl = `{"seq":1,"tick":0,"id":1,"state":"ready","reason":"admitted"}
{"seq":2,"tick":0,"id":1,"state":"running","reason":"dispatch"}
{"seq":3,"tick":0,"id":1,"state":"done","reason":"completed"}
`
	hash := sha256.Sum256([]byte(jsonl))
	r := Report{Admitted: 1}
	if err := observeTrace(context.Background(), trace, &r); err != nil || r.TraceSHA256 != hex.EncodeToString(hash[:]) {
		t.Fatalf("v1 trace digest changed: %s, %v", r.TraceSHA256, err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	interrupt := &cancelOnCheck{Context: ctx, cancel: stop, remaining: 2}
	r = Report{Admitted: 1}
	if err := observeTrace(interrupt, trace, &r); !errors.Is(err, context.Canceled) || r.TraceSHA256 != "" || r.Completed != 0 {
		t.Fatalf("interrupted observation produced a report: %+v, %v", r, err)
	}
}

type cancelOnCheck struct {
	context.Context
	cancel    context.CancelFunc
	remaining int
}

func (c *cancelOnCheck) Err() error {
	c.remaining--
	if c.remaining == 0 {
		c.cancel()
	}
	return c.Context.Err()
}
