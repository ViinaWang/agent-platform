package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/contract"
)

func TestMockApprovalScenarios(t *testing.T) {
	tests := []struct {
		scenario string
		code     int
		rows     int
		last     contract.Kind
		wantErr  string
	}{
		{"approve", 0, 5, contract.Completed, "mock decision: approve; no changes applied\n"},
		{"reject", 0, 5, contract.Completed, "mock decision: reject; no changes applied\n"},
		{"suspend", 75, 2, contract.Delta, "mock proposal suspended; no changes applied\n"},
		{"unexpected", 2, 0, "", "invalid scenario; use approve, reject or suspend\n"},
	}
	for _, tc := range tests {
		t.Run(tc.scenario, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := command(t.Context(), []string{"-seed=7", "-scenario=" + tc.scenario}, &stdout, &stderr)
			if code != tc.code || stderr.String() != tc.wantErr {
				t.Fatalf("status=%d stderr=%q", code, stderr.String())
			}
			if tc.rows == 0 {
				if stdout.Len() != 0 {
					t.Fatalf("unexpected stdout: %q", stdout.String())
				}
				return
			}
			rows := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
			if len(rows) != tc.rows {
				t.Fatalf("got %d stdout rows, want %d: %q", len(rows), tc.rows, stdout.String())
			}
			var e contract.Event
			if err := json.Unmarshal([]byte(rows[len(rows)-1]), &e); err != nil || e.Kind != tc.last {
				t.Fatalf("last event %+v (%v); want %s", e, err, tc.last)
			}
		})
	}
}

func TestMockApprovalCanCancelBeforeHost(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := command(t.Context(), []string{"-seed=7", "-scenario=approve", "-cancel-after=1"}, &stdout, &stderr)
	if code != 130 || stderr.Len() != 0 || !strings.Contains(stdout.String(), `"kind":"run.canceled"`) {
		t.Fatalf("status=%d stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
}
