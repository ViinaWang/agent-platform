package blackbox

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
)

type loadReport struct {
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

func TestAORLoadReportSchemaAndScale(t *testing.T) {
	for _, size := range []int{100, 1000, 10000} {
		for _, scenario := range []string{"wait", "overload", "cancel"} {
			t.Run(fmt.Sprintf("%s/%d", scenario, size), func(t *testing.T) {
				got := execute(t, "aor", "load-report", "-scenario", scenario, "-tasks", strconv.Itoa(size))
				if got.code != 0 || len(got.stderr) != 0 {
					t.Fatalf("exit=%d stderr=%q", got.code, got.stderr)
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(got.stdout, &fields); err != nil || len(fields) != 15 {
					t.Fatalf("expected all 15 v1 schema fields: %v %v", fields, err)
				}
				r := lines[loadReport](t, got.stdout)
				if len(r) != 1 {
					t.Fatal("expected one report")
				}
				want := loadReport{
					Version: 1, Scenario: scenario, Requests: size, Capacity: size,
					AdmissionAttempts: size, Admitted: size, PeakActive: size,
					Completed: size, Dispatches: 2 * size, Transitions: 6 * size, VirtualTicks: 3,
					TraceSHA256: r[0].TraceSHA256,
				}
				switch scenario {
				case "overload":
					want.Capacity, want.PeakActive = size/10, size/10
					want.AdmissionAttempts, want.BackpressureRetries, want.VirtualTicks = size+9, 9, 30
				case "cancel":
					want.Completed, want.Canceled = size/2, size/2
					want.Dispatches, want.Transitions, want.VirtualTicks = 3*size/2, 5*size, 1
				}
				hash, err := hex.DecodeString(want.TraceSHA256)
				if err != nil || len(hash) != 32 || r[0] != want {
					t.Fatalf("got %+v, want %+v with a valid trace hash", r[0], want)
				}
				if size == 100 {
					again := execute(t, "aor", "load-report", "-scenario", scenario, "-tasks", "100")
					if again.code != 0 || len(again.stderr) != 0 || !bytes.Equal(got.stdout, again.stdout) {
						t.Fatal("separate invocations produced different deterministic reports")
					}
				}
			})
		}
	}
}

func TestAORLoadReportUsage(t *testing.T) {
	for _, flags := range [][]string{{"-tasks=999"}, {"-tasks=0"}, {"-scenario=bad"}, {"extra"}} {
		got := execute(t, "aor", append([]string{"load-report"}, flags...)...)
		if got.code != 2 || len(got.stdout) != 0 || len(got.stderr) == 0 {
			t.Fatalf("expected usage failure for %v, got %+v", flags, got)
		}
	}
}
