package blackbox

import (
	"strings"
	"testing"
)

func TestPAModelProcessRequiresOptInAndTLSBeforeInput(t *testing.T) {
	for _, tc := range []struct {
		args []string
		diagnostic string
	}{
		{[]string{"model", "-endpoint=https://127.0.0.1:1/v1/chat/completions", "-model=fixture"}, "explicit -allow-send"},
		{[]string{"model", "-allow-send", "-endpoint=http://127.0.0.1:1/v1/chat/completions", "-model=fixture"}, "exact HTTPS"},
		{[]string{"model", "-allow-send", "-max-completion-tokens=fixture-only-diagnostic"}, "invalid provider flags"},
	} {
		got := execute(t, "pa", tc.args...)
		if got.code != 2 || len(got.stdout) != 0 || !strings.Contains(string(got.stderr), tc.diagnostic) ||
			strings.Contains(string(got.stderr), "fixture-only-diagnostic") {
			t.Fatal("model command did not fail with a safe pre-input diagnostic")
		}
	}
}
