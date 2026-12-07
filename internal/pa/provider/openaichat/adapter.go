// Package openaichat is an opt-in adapter for a small text-only subset of
// OpenAI-compatible Chat Completions. No endpoint or credential is discovered.
package openaichat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MaxPromptBytes = 32 << 10
	maxTokenBytes  = 2048
	maxOutputTokens = 2048
	requestTimeout = 45 * time.Second
)

var (
	ErrConfig      = errors.New("invalid provider configuration")
	ErrTransport   = errors.New("provider connection or read failed")
	ErrRedirect    = errors.New("provider redirect refused")
	ErrProtocol    = errors.New("invalid or unsupported provider stream")
	ErrIncomplete  = errors.New("provider stream ended before a complete response")
	ErrRemote      = errors.New("provider reported an error")
	ErrLimit       = errors.New("provider stream exceeded a configured limit")
)

type Config struct {
	Endpoint            string
	Model               string
	Prompt              string
	Token               string
	MaxCompletionTokens int
}

type Adapter struct {
	endpoint *url.URL
	config   Config
	client   *http.Client
	messages []message
}

func New(c Config) (*Adapter, error) {
	return newWithTransport(c, defaultTransport())
}

func defaultTransport() *http.Transport {
	return &http.Transport{
		DialContext: (&net.Dialer{Timeout: 8 * time.Second}).DialContext,
		ForceAttemptHTTP2: true,
		TLSHandshakeTimeout: 8 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
		DisableKeepAlives: true,
		DisableCompression: true,
		// Proxy intentionally nil: environment variables cannot reroute it.
	}
}

func newWithTransport(c Config, transport http.RoundTripper) (*Adapter, error) {
	if err := ValidateSelection(c.Endpoint, c.Model, c.MaxCompletionTokens); err != nil {
		return nil, err
	}
	if len(c.Prompt) == 0 || len(c.Prompt) > MaxPromptBytes || !utf8.ValidString(c.Prompt) ||
		strings.TrimSpace(c.Prompt) == "" || strings.ContainsRune(c.Prompt, 0) {
		return nil, fmt.Errorf("%w: provide a nonempty UTF-8 prompt within the byte limit", ErrConfig)
	}
	return newWithMessages(c, []message{{Role: "user", Content: c.Prompt}}, transport)
}

func newWithMessages(c Config, messages []message, transport http.RoundTripper) (*Adapter, error) {
	if len(c.Token) > maxTokenBytes || strings.ContainsFunc(c.Token, func(r rune) bool { return r < 33 || r > 126 }) {
		return nil, fmt.Errorf("%w: bearer token has invalid characters or length", ErrConfig)
	}
	if transport == nil {
		return nil, ErrConfig
	}
	u, _ := url.Parse(c.Endpoint)
	return &Adapter{
		endpoint: u,
		config: c,
		messages: messages,
		client: &http.Client{
			Transport: transport,
			Timeout: requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// ValidateSelection returns generic, non-echoing errors before the command
// reads its explicit stdin prompt or optional credential.
func ValidateSelection(endpoint, model string, outputLimit int) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || len(endpoint) > 1024 ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(endpoint, "#") ||
		u.RawPath != "" || path.Clean(u.Path) != u.Path || !strings.HasSuffix(u.Path, "/v1/chat/completions") {
		return fmt.Errorf("%w: choose an exact HTTPS /v1/chat/completions endpoint with no credentials, query, or fragment", ErrConfig)
	}
	if strings.TrimSpace(model) == "" || len(model) > 128 || !utf8.ValidString(model) ||
		strings.ContainsFunc(model, unicode.IsControl) || outputLimit < 1 || outputLimit > maxOutputTokens {
		return fmt.Errorf("%w: choose an explicit model and a completion token limit between 1 and 2048", ErrConfig)
	}
	return nil
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type requestPayload struct {
	Model               string    `json:"model"`
	Messages            []message `json:"messages"`
	Stream              bool      `json:"stream"`
	N                   int       `json:"n"`
	MaxCompletionTokens int       `json:"max_completion_tokens"`
}

func (a *Adapter) Open(ctx context.Context) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(requestPayload{
		Model: a.config.Model, Messages: a.messages,
		Stream: true, N: 1, MaxCompletionTokens: a.config.MaxCompletionTokens,
	})
	if err != nil {
		return nil, ErrConfig
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, ErrConfig
	}
	// No replay of the POST body by HTTP transport, and no credential sent
	// to redirected origins even when they advertise the same scheme.
	req.GetBody = nil
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	if a.config.Token != "" {
		req.Header.Set("Authorization", "Bearer "+a.config.Token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		if cause := ctx.Err(); cause != nil {
			return nil, cause
		}
		// net/http errors may include a selected URL or an untrusted string.
		return nil, ErrTransport
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			return nil, ErrRedirect
		}
		return nil, fmt.Errorf("%w (HTTP %d)", ErrRemote, resp.StatusCode)
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	encoding := resp.Header.Get("Content-Encoding")
	if err != nil || media != "text/event-stream" || (encoding != "" && !strings.EqualFold(encoding, "identity")) {
		resp.Body.Close()
		return nil, ErrProtocol
	}
	return newStream(resp.Body, a.config.Token), nil
}
