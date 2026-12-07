package loadprobe

import (
	"context"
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
	if err := observe(k, &r); err != nil {
		t.Fatal(err)
	}
	bad := base
	bad.AdmissionAttempts++
	if err := observe(k, &bad); err == nil {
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
	if err := observeTrace(events, &bad); err == nil || !strings.Contains(err.Error(), "non-FIFO") {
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
