package openaichat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ViinaWang/agent-platform/internal/contract"
	"github.com/ViinaWang/agent-platform/internal/pa/run"
)

const secret = "fixture-only-bearer"

func testConfig(endpoint, token string) Config {
	return Config{Endpoint: endpoint, Model: "mock-model", Prompt: "explicit fixture prompt", Token: token, MaxCompletionTokens: 32}
}

func TestLocalHTTPSStreamsTextAndRedactsLiteralBearer(t *testing.T) {
	captured := make(chan requestPayload, 1)
	count := atomic.Int32{}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" ||
			r.Header.Get("Authorization") != "Bearer "+secret || r.Header.Get("Accept") != "text/event-stream" ||
			r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected fixture request shape")
		}
		var payload requestPayload
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if err := d.Decode(&payload); err != nil {
			t.Errorf("fixture payload: %v", err)
		}
		captured <- payload
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		wire := "\ufeff: comment\r\n\r\n" +
			"data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\"},\"finish_reason\":null}]}\r\n\r\n" +
			"data: {\"choices\":[{\"index\":0,\n" +
			"data: \"delta\":{\"content\":\"Hi fixture-\"},\"finish_reason\":null}]}\n\n" +
			"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"only-bearer,你好\"},\"finish_reason\":\"stop\"}]}\n\n" +
			"data: {\"choices\":[],\"usage\":{\"completion_tokens\":5}}\n\n" +
			"data: [DONE]\n\n" +
			"data: deliberately ignored after DONE\n\n"
		for i := 0; i < len(wire); i += 7 {
			if _, err := io.WriteString(w, wire[i:min(i+7, len(wire))]); err != nil {
				break
			}
			w.(http.Flusher).Flush()
		}
	}))
	defer s.Close()
	a, err := newWithTransport(testConfig(s.URL+"/v1/chat/completions", secret), s.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	var events []contract.Event
	r, err := run.ExecuteProvider(t.Context(), "test", a, nil, func(e contract.Event) error {
		events = append(events, e)
		return nil
	})
	if err != nil || r.Phase != run.Finished || len(events) < 3 || events[len(events)-1].Kind != contract.Completed {
		t.Fatalf("result=%+v count=%d error=%v", r, len(events), err)
	}
	got := ""
	for _, e := range events {
		got += e.Text
	}
	if got != "Hi [redacted],你好" || count.Load() != 1 {
		t.Fatal("wrong redacted text or request count")
	}
	request := <-captured
	if request.Model != "mock-model" || !request.Stream || request.N != 1 || request.MaxCompletionTokens != 32 ||
		len(request.Messages) != 1 || request.Messages[0] != (message{Role: "user", Content: "explicit fixture prompt"}) {
		t.Fatalf("wrong fixture request schema: %+v", request)
	}
}

func TestRedirectNeverForwardsOrRetries(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			hits := atomic.Int32{}
			other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
			defer other.Close()
			calls := atomic.Int32{}
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				http.Redirect(w, r, other.URL+"/never-forward", status)
			}))
			defer s.Close()
			a, err := newWithTransport(testConfig(s.URL+"/v1/chat/completions", secret), s.Client().Transport)
			if err != nil {
				t.Fatal(err)
			}
			body, err := a.Open(t.Context())
			if body != nil || !errors.Is(err, ErrRedirect) || calls.Load() != 1 || hits.Load() != 0 {
				t.Fatalf("redirect was not refused: %v", err)
			}
		})
	}
}

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSafeHTTPDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		mime string
		want error
	}{
		{"transport", 0, "", ErrTransport},
		{"server error", 429, "application/json", ErrRemote},
		{"wrong MIME", 200, "application/json", ErrProtocol},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := newWithTransport(testConfig("https://adapter.invalid/v1/chat/completions", secret),
				fakeTransport(func(r *http.Request) (*http.Response, error) {
					r.Body.Close()
					if tc.code == 0 {
						return nil, fmt.Errorf("untrusted transport %s", secret)
					}
					return &http.Response{
						StatusCode: tc.code, Header: http.Header{"Content-Type": {tc.mime}},
						Body: io.NopCloser(strings.NewReader(secret)),
					}, nil
				}))
			if err != nil {
				t.Fatal(err)
			}
			body, err := a.Open(t.Context())
			if body != nil || !errors.Is(err, tc.want) || strings.Contains(err.Error(), secret) {
				t.Fatal("unexpected or sensitive diagnostic")
			}
		})
	}
}

type observedBody struct {
	io.ReadCloser
	deltaShown <-chan struct{}
	nextRead   chan struct{}
	once       sync.Once
}

func (b *observedBody) Read(p []byte) (int, error) {
	select {
	case <-b.deltaShown:
		b.once.Do(func() { close(b.nextRead) })
	default:
	}
	return b.ReadCloser.Read(p)
}

func TestCancelUnblocksLocalSSEAndClosesRequest(t *testing.T) {
	ended := make(chan struct{})
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(ended)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"visible\"}}]}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	deltaShown, nextRead := make(chan struct{}), make(chan struct{})
	a, err := newWithTransport(testConfig(s.URL+"/v1/chat/completions", ""), fakeTransport(func(r *http.Request) (*http.Response, error) {
		resp, err := s.Client().Transport.RoundTrip(r)
		if err == nil {
			resp.Body = &observedBody{ReadCloser: resp.Body, deltaShown: deltaShown, nextRead: nextRead}
		}
		return resp, err
	}))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		select {
		case <-nextRead:
			cancel()
		case <-ctx.Done():
		}
	}()
	var kinds []contract.Kind
	_, err = run.ExecuteProvider(ctx, "test", a, nil, func(e contract.Event) error {
		kinds = append(kinds, e.Kind)
		if e.Kind == contract.Delta {
			close(deltaShown)
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || len(kinds) != 3 ||
		kinds[0] != contract.Started || kinds[1] != contract.Delta || kinds[2] != contract.Canceled {
		t.Fatalf("kinds=%v error=%v", kinds, err)
	}
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream request remained open")
	}
}

func TestRejectUnsafeSelectionBeforeOpening(t *testing.T) {
	for _, endpoint := range []string{
		"http://adapter.invalid/v1/chat/completions",
		"https://user:pass@adapter.invalid/v1/chat/completions",
		"https://adapter.invalid/v1/chat/completions?secret=fixture",
		"https://adapter.invalid/v1/chat/completions#",
		"https://adapter.invalid/path/../v1/chat/completions",
		"https://adapter.invalid/v1/chat%2fcompletions",
		"https://adapter.invalid/v1/responses",
	} {
		if err := ValidateSelection(endpoint, "model", 12); !errors.Is(err, ErrConfig) || strings.Contains(err.Error(), endpoint) {
			t.Fatal("unsafe selection accepted or echoed")
		}
	}
}
