package openaichat

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	maxLineBytes    = 32 << 10
	maxEventBytes   = 32 << 10
	maxNetworkBytes = 2 << 20
	maxTextBytes    = 128 << 10
	chunkTextBytes  = 8 << 10
	maxJSONDepth    = 32
)

type frame struct {
	Seq  uint64 `json:"seq"`
	Kind string `json:"type"`
	Text string `json:"text,omitempty"`
}

type stream struct {
	body      io.ReadCloser
	reader    *bufio.Reader
	closeOnce sync.Once
	pending   []byte
	err       error
	finished  bool // saw a supported finish_reason, awaiting [DONE]
	lines     int
	readBytes int
	textBytes int
	outBytes  int
	seq       uint64
	filter    tokenFilter
}

func newStream(body io.ReadCloser, token string) *stream {
	return &stream{
		body: body,
		reader: bufio.NewReaderSize(io.LimitReader(body, maxNetworkBytes+1), maxLineBytes),
		filter: tokenFilter{key: token},
	}
}

func (s *stream) Close() error {
	s.closeOnce.Do(func() { _ = s.body.Close() })
	return nil
}

func (s *stream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(s.pending) == 0 && s.err == nil {
		done, err := s.next()
		if err != nil || done {
			if err == nil {
				err = io.EOF
			}
			s.err = err
			s.Close()
		}
	}
	if len(s.pending) == 0 {
		return 0, s.err
	}
	n := copy(p, s.pending)
	s.pending = s.pending[n:]
	return n, nil
}

func (s *stream) next() (bool, error) {
	data, err := s.event()
	if err != nil {
		return false, err
	}
	if bytes.Equal(bytes.TrimSpace(data), []byte("[DONE]")) {
		if !s.finished {
			return false, ErrIncomplete
		}
		if err := s.text(s.filter.write("", true)); err != nil {
			return false, err
		}
		s.append("stop", "")
		return true, nil
	}
	delta, stop, meta, err := decodeChunk(data)
	if err != nil {
		return false, err
	}
	if meta {
		if !s.finished {
			return false, ErrProtocol
		}
		return false, nil
	}
	if s.finished {
		return false, ErrProtocol // never pass post-finish text to the caller
	}
	s.textBytes += len(delta)
	if s.textBytes > maxTextBytes {
		return false, ErrLimit
	}
	if err := s.text(s.filter.write(delta, false)); err != nil {
		return false, err
	}
	s.finished = stop
	return false, nil
}

func (s *stream) append(kind, text string) {
	s.seq++
	// These fixed strings and a sequence integer cannot fail to marshal.
	record, _ := json.Marshal(frame{Seq: s.seq, Kind: kind, Text: text})
	s.pending = append(s.pending, record...)
	s.pending = append(s.pending, '\n')
}

func (s *stream) text(value string) error {
	s.outBytes += len(value)
	if s.outBytes > maxTextBytes {
		return ErrLimit
	}
	for len(value) > chunkTextBytes {
		next := chunkTextBytes
		for !utf8.RuneStart(value[next]) {
			next--
		}
		s.append("delta", value[:next])
		value = value[next:]
	}
	if value != "" {
		s.append("delta", value)
	}
	return nil
}

func (s *stream) event() ([]byte, error) {
	var data []byte
	lines := 0
	var kind string
	for {
		line, err := s.reader.ReadSlice('\n')
		s.lines++
		s.readBytes += len(line)
		switch {
		case errors.Is(err, bufio.ErrBufferFull), s.readBytes > maxNetworkBytes:
			return nil, ErrLimit
		case errors.Is(err, io.EOF):
			return nil, ErrIncomplete
		case err != nil:
			return nil, ErrTransport
		}
		line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
		if s.lines == 1 {
			line = bytes.TrimPrefix(line, []byte{0xef, 0xbb, 0xbf})
		}
		if len(line) == 0 {
			if kind == "error" {
				return nil, ErrRemote
			}
			if lines == 0 {
				kind = ""
				continue
			}
			if kind != "" && kind != "message" {
				return nil, ErrProtocol
			}
			return data, nil
		}
		if line[0] == ':' {
			continue
		}
		name, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(name) {
		case "event":
			kind = string(value)
		case "data":
			if lines > 0 {
				data = append(data, '\n')
			}
			if len(data)+len(value) > maxEventBytes {
				return nil, ErrLimit
			}
			data = append(data, value...)
			lines++
		}
	}
}

type choice struct {
	Index  *int                       `json:"index"`
	Delta  map[string]json.RawMessage `json:"delta"`
	Finish *string                    `json:"finish_reason"`
}

type response struct {
	Choices []choice        `json:"choices"`
	Error   json.RawMessage `json:"error"`
}

func decodeChunk(data []byte) (text string, stop, meta bool, err error) {
	if !utf8.Valid(data) || !uniqueJSON(data) {
		return "", false, false, ErrProtocol
	}
	var r response
	if err := json.Unmarshal(data, &r); err != nil {
		return "", false, false, ErrProtocol
	}
	if len(r.Error) != 0 && string(r.Error) != "null" {
		return "", false, false, ErrRemote
	}
	if r.Choices == nil || len(r.Choices) > 1 {
		return "", false, false, ErrProtocol
	}
	if len(r.Choices) == 0 {
		return "", false, true, nil
	}
	c := r.Choices[0]
	if c.Index == nil || *c.Index != 0 || c.Delta == nil {
		return "", false, false, ErrProtocol
	}
	for key, field := range c.Delta {
		switch key {
		case "role":
			var role string
			if json.Unmarshal(field, &role) != nil || role != "assistant" {
				return "", false, false, ErrProtocol
			}
		case "content":
			if json.Unmarshal(field, &text) != nil {
				return "", false, false, ErrProtocol
			}
		default:
			// Refusal, structured content, reasoning and tool/function
			// requests are outside this deliberately narrow text adapter.
			return "", false, false, ErrProtocol
		}
	}
	if c.Finish != nil {
		switch *c.Finish {
		case "stop":
			stop = true
		case "length":
			return "", false, false, ErrLimit
		default:
			return "", false, false, ErrProtocol
		}
	}
	return text, stop, false, nil
}

// uniqueJSON rejects equivalent duplicate keys before unmarshalling and
// bounds nested metadata. It accepts a single object only.
func uniqueJSON(data []byte) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	t, err := d.Token()
	if err != nil || t != json.Delim('{') || !walk(d, t, 1) {
		return false
	}
	_, err = d.Token()
	return err == io.EOF
}

func walk(d *json.Decoder, t json.Token, level int) bool {
	if level > maxJSONDepth {
		return false
	}
	start, composite := t.(json.Delim)
	if !composite {
		return true
	}
	keys := map[string]bool{}
	for d.More() {
		if start == '{' {
			k, err := d.Token()
			key, ok := k.(string)
			// Semantic key aliases under encoding/json's case-insensitive
			// field matching are ambiguous too.
			normalized := foldKey(key)
			if err != nil || !ok || keys[normalized] {
				return false
			}
			keys[normalized] = true
		}
		child, err := d.Token()
		if err != nil || !walk(d, child, level+1) {
			return false
		}
	}
	end, err := d.Token()
	return err == nil && ((start == '{' && end == json.Delim('}')) || (start == '[' && end == json.Delim(']')))
}

// foldKey uses the same minimum-rune representative as encoding/json's
// Unicode simple-fold matching, including aliases of ASCII structural keys.
func foldKey(key string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, key)
}

// tokenFilter redacts a literal configured bearer even when it is echoed
// across adjacent deltas. It retains only an unfinished matching suffix.
type tokenFilter struct{ key, tail string }

func (f *tokenFilter) write(part string, final bool) string {
	if f.key == "" {
		return part
	}
	rest := f.tail + part
	f.tail = ""
	var out strings.Builder
	for {
		i := strings.Index(rest, f.key)
		if i < 0 {
			break
		}
		out.WriteString(rest[:i])
		out.WriteString("[redacted]")
		rest = rest[i+len(f.key):]
	}
	if !final {
		for n := min(len(rest), len(f.key)-1); n > 0; n-- {
			if strings.HasSuffix(rest, f.key[:n]) {
				f.tail = rest[len(rest)-n:]
				rest = rest[:len(rest)-n]
				break
			}
		}
	}
	out.WriteString(rest)
	return out.String()
}
