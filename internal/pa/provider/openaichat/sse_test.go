package openaichat

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

const finishEvent = "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"
const doneEvent = "data: [DONE]\n\n"

func TestRejectInvalidOrIncompleteSSE(t *testing.T) {
	wrong := []struct {
		name, wire string
		want       error
	}{
		{"empty", "", ErrIncomplete},
		{"missing done", finishEvent, ErrIncomplete},
		{"done without stop", doneEvent, ErrIncomplete},
		{"partial done", finishEvent + "data: [DONE]", ErrIncomplete},
		{"remote JSON error", "data: {\"error\":{\"message\":\"fixture-only-bearer\"}}\n\n", ErrRemote},
		{"remote SSE error", "event: error\ndata: fixture-only-bearer\n\n", ErrRemote},
		{"unknown event", "event: another\ndata: {}\n\n", ErrProtocol},
		{"empty choices before stop", "data: {\"choices\":[]}\n\n", ErrProtocol},
		{"late choice", finishEvent + finishEvent + doneEvent, ErrProtocol},
		{"malformed JSON", "data: {\"choices\":\n\n", ErrProtocol},
		{"ambiguous duplicate", "data: {\"choices\":[],\"CHOICES\":[]}\n\n", ErrProtocol},
		{"nested Unicode alias", "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":null,\"finiſh_reason\":null}]}\n\n" + finishEvent + doneEvent, ErrProtocol},
		{"multiple JSON objects", "data: {} {}\n\n", ErrProtocol},
		{"foreign choice index", "data: {\"choices\":[{\"index\":1,\"delta\":{}}]}\n\n", ErrProtocol},
		{"incorrect role", "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"system\"}}]}\n\n", ErrProtocol},
		{"tool output", "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"do not emit\",\"tool_calls\":[]}}]}\n\n", ErrProtocol},
		{"length finish", "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"length\"}]}\n\n", ErrLimit},
		{"tool finish", "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n", ErrProtocol},
		{"bad UTF-8", "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"\xff\"}}]}\n\n", ErrProtocol},
		{"oversized line", "data: " + strings.Repeat("x", maxLineBytes) + "\n\n", ErrLimit},
		{"oversized event", strings.Repeat("data: "+strings.Repeat("x", maxEventBytes/2)+"\n", 3) + "\n", ErrLimit},
		{"oversized connection", strings.Repeat(": ignored\n", maxNetworkBytes/10+50), ErrLimit},
		{"deep metadata", "data: {\"choices\":[{\"index\":0,\"delta\":{}}],\"nested\":" + strings.Repeat("[", maxJSONDepth+1) + strings.Repeat("]", maxJSONDepth+1) + "}\n\n", ErrProtocol},
	}
	for _, tc := range wrong {
		t.Run(tc.name, func(t *testing.T) {
			r := newStream(io.NopCloser(strings.NewReader(tc.wire)), secret)
			defer r.Close()
			out, err := io.ReadAll(r)
			if !errors.Is(err, tc.want) || strings.Contains(err.Error(), secret) ||
				strings.Contains(string(out), `"type":"stop"`) || strings.Contains(string(out), "do not emit") {
				t.Fatal("accepted an invalid stream or leaked diagnostic content")
			}
		})
	}
}

func textEvent(content string) string {
	// Fixture data uses only simple Unicode or '<', both legal inside a
	// JSON string without extra escaping.
	return "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"" + content + "\"}}]}\n\n"
}

func TestBoundRawAndRenderedText(t *testing.T) {
	for _, tc := range []struct{ text, token string }{
		{strings.Repeat("x", chunkTextBytes), ""},
		{strings.Repeat("x", chunkTextBytes), "x"}, // replacement expansion
	} {
		wire := strings.Repeat(textEvent(tc.text), maxTextBytes/chunkTextBytes+1) + finishEvent + doneEvent
		r := newStream(io.NopCloser(strings.NewReader(wire)), tc.token)
		out, err := io.ReadAll(r)
		r.Close()
		if !errors.Is(err, ErrLimit) || strings.Contains(string(out), `"type":"stop"`) {
			t.Fatal("oversized output was treated as complete")
		}
	}
}

func TestTextChunkingKeepsValidUTF8AndBoundedRunFrames(t *testing.T) {
	value := strings.Repeat("<", chunkTextBytes-1) + "你" + strings.Repeat("<", chunkTextBytes)
	r := newStream(io.NopCloser(strings.NewReader(textEvent(value)+finishEvent+doneEvent)), "")
	defer r.Close()
	lines := bufio.NewScanner(r)
	n := 0
	last := ""
	var reconstructed strings.Builder
	for lines.Scan() {
		raw := lines.Bytes()
		var f frame
		n++
		if len(raw) >= 64<<10 || json.Unmarshal(raw, &f) != nil || f.Seq != uint64(n) {
			t.Fatal("invalid or oversized normalized frame")
		}
		reconstructed.WriteString(f.Text)
		last = f.Kind
	}
	if lines.Err() != nil || last != "stop" || reconstructed.String() != value || n < 4 {
		t.Fatal("fragmented Unicode reconstruction failed")
	}
}
