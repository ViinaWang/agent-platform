package run

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const maxFrameBytes = 64 * 1024

// Provider opens a mock-compatible stream. Open must honor ctx, and stream
// Close must be safe concurrently with Read and unblock it. A read can return
// any byte fragment; only the newline ends a frame.
type Provider interface {
	Open(context.Context) (io.ReadCloser, error)
}

// ScriptedProvider serves immutable fragments, without timers, endpoints or
// credentials. Each Open begins a fresh stream.
type ScriptedProvider struct {
	Fragments []string
}

func (s ScriptedProvider) Open(ctx context.Context) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	readers := make([]io.Reader, 0, len(s.Fragments))
	for _, fragment := range s.Fragments {
		readers = append(readers, strings.NewReader(fragment))
	}
	return io.NopCloser(io.MultiReader(readers...)), nil
}

var ErrInvalidFrame = errors.New("invalid provider frame")
var ErrMissingTerminal = errors.New("provider stream ended without a terminal frame")

type frame struct {
	Seq         uint64 `json:"seq"`
	Kind        string `json:"type"`
	Text        string `json:"text,omitempty"`
	Path        string `json:"path,omitempty"`
	Replacement string `json:"replacement,omitempty"`
}

func readFrame(reader *bufio.Reader) (frame, error) {
	line, err := reader.ReadSlice('\n')
	switch {
	case errors.Is(err, bufio.ErrBufferFull):
		return frame{}, fmt.Errorf("%w: frame exceeds size limit", ErrInvalidFrame)
	case errors.Is(err, io.EOF) && len(line) != 0:
		return frame{}, fmt.Errorf("%w: unterminated frame", ErrInvalidFrame)
	case errors.Is(err, io.EOF):
		return frame{}, ErrMissingTerminal
	case err != nil:
		return frame{}, err
	}
	return decodeFrame(line)
}

func decodeFrame(raw []byte) (frame, error) {
	bad := func(reason string) (frame, error) {
		return frame{}, fmt.Errorf("%w: %s", ErrInvalidFrame, reason)
	}
	if !utf8.Valid(raw) {
		return bad("invalid UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return bad("expected an object")
	}
	var f frame
	seen := make(map[string]bool, 5)
	for d.More() {
		k, err := d.Token()
		key, ok := k.(string)
		if err != nil || !ok || seen[key] {
			return bad("malformed or duplicate field")
		}
		seen[key] = true
		var rawValue json.RawMessage
		if err := d.Decode(&rawValue); err != nil || bytes.Equal(rawValue, []byte("null")) {
			return bad("invalid or null value")
		}
		var dst any
		switch key {
		case "seq":
			dst = &f.Seq
		case "type":
			dst = &f.Kind
		case "text":
			dst = &f.Text
		case "path":
			dst = &f.Path
		case "replacement":
			dst = &f.Replacement
		default:
			return bad("unknown field")
		}
		if err := json.Unmarshal(rawValue, dst); err != nil {
			return bad("invalid field type")
		}
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') {
		return bad("incomplete object")
	}
	if _, err := d.Token(); err != io.EOF {
		return bad("extra input after frame")
	}
	if !seen["seq"] || !seen["type"] || f.Seq == 0 {
		return bad("missing envelope")
	}
	switch f.Kind {
	case "delta":
		if len(seen) != 3 || !seen["text"] || f.Text == "" {
			return bad("delta requires non-empty text only")
		}
	case "proposal":
		if len(seen) != 4 || !seen["path"] || !seen["replacement"] {
			return bad("proposal requires a path and replacement")
		}
	case "stop", "error":
		if len(seen) != 2 {
			return bad("terminal frame cannot contain payload fields")
		}
	default:
		return bad("unknown frame type")
	}
	return f, nil
}
