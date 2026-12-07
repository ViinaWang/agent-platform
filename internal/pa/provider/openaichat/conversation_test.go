package openaichat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestConversationTLSExactBoundedRoleOrderAndRedaction(t *testing.T) {
	const token = "ci-fake-bearer-token"
	type request struct {
		Path, Auth string
		Values map[string]json.RawMessage
	}
	requests := make(chan request, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid fixture shape", 400)
			return
		}
		requests <- request{r.URL.Path, r.Header.Get("Authorization"), body}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"reply 仓颉 ci-fake-\"},\"finish_reason\":null}]}\n\n")
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"bearer-token\"},\"finish_reason\":\"stop\"}]}\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	history := []HistoryPair{{"first user\r\n", "first assistant"}, {"second user", "second assistant"}}
	c := ConversationConfig{
		Endpoint: server.URL + "/v1/chat/completions", Model: "loopback-test",
		Prompt: "new user 仓颉\n", Token: token, MaxCompletionTokens: 64, History: history,
	}
	a, err := newConversationWithTransport(c, server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	// A copied request cannot be changed behind the visible preview.
	history[0].UserText = "not selected"
	body, err := a.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	stream, err := io.ReadAll(body)
	body.Close()
	if err != nil || strings.Contains(string(stream), token) ||
		!strings.Contains(string(stream), "[redacted]") || !strings.Contains(string(stream), "reply 仓颉") {
		t.Fatalf("unexpected scrubbed stream: %q (%v)", stream, err)
	}
	got := <-requests
	if got.Path != "/v1/chat/completions" || got.Auth != "Bearer "+token || len(got.Values) != 5 ||
		string(got.Values["model"]) != "\"loopback-test\"" || string(got.Values["n"]) != "1" ||
		string(got.Values["stream"]) != "true" || string(got.Values["max_completion_tokens"]) != "64" {
		t.Fatalf("unexpected request shape or credentials")
	}
	var messages []message
	want := []message{{"user", "first user\r\n"}, {"assistant", "first assistant"},
		{"user", "second user"}, {"assistant", "second assistant"}, {"user", "new user 仓颉\n"}}
	if err := json.Unmarshal(got.Values["messages"], &messages); err != nil || len(messages) != len(want) {
		t.Fatalf("unexpected message count: %+v (%v)", messages, err)
	}
	for i, item := range messages {
		if item != want[i] {
			t.Fatalf("message %d lost exact role/text ordering", i)
		}
	}
	if len(requests) != 0 {
		t.Fatal("one adapter open unexpectedly produced repeated requests")
	}
}

func TestConversationTLSDoesNotFollowRedirectOrEchoBody(t *testing.T) {
	var contacted, redirected atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			contacted.Add(1)
			http.Redirect(w, r, "/wrong", http.StatusTemporaryRedirect)
		} else {
			redirected.Add(1)
			http.Error(w, "fixture secret not for diagnostic", 500)
		}
	}))
	defer server.Close()
	a, err := newConversationWithTransport(ConversationConfig{
		Endpoint: server.URL + "/v1/chat/completions", Model: "loopback-only",
		Prompt: "fixture", Token: "synthetic-token", MaxCompletionTokens: 10,
	}, server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Open(context.Background()); !errors.Is(err, ErrRedirect) || contacted.Load() != 1 || redirected.Load() != 0 {
		t.Fatalf("unexpected redirect behavior: %v, %d %d", err, contacted.Load(), redirected.Load())
	}
}

func TestConversationStrictSelectionAndByteLimits(t *testing.T) {
	base := ConversationConfig{Endpoint: "https://unused.example.invalid/v1/chat/completions",
		Model: "fixture", Prompt: "prompt", MaxCompletionTokens: 20}
	tests := []ConversationConfig{base, base, base, base}
	tests[0].History = make([]HistoryPair, MaxHistoryPairs+1)
	tests[1].History = []HistoryPair{{strings.Repeat("p", MaxConversationBytes-3), "a"}}
	tests[2].History = []HistoryPair{{"u", "a\u202E"}}
	tests[3].Model = "fixture\u202E"
	for i, c := range tests {
		if _, err := NewConversation(c); !errors.Is(err, ErrConfig) {
			t.Fatalf("case %d: invalid conversation accepted: %v", i, err)
		}
	}
	base.History = []HistoryPair{{strings.Repeat("p", MaxConversationBytes-len(base.Prompt)-1), "a"}}
	if _, err := NewConversation(base); err != nil {
		t.Fatalf("exact aggregate byte boundary rejected: %v", err)
	}
}
