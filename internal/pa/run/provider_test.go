package run

import (
	"bufio"
	"errors"
	"strings"
	"testing"
)

func TestReadFrameRejectsMalformedInput(t *testing.T) {
	tests := map[string]string{
		"blank":              "\n",
		"truncated":          `{"seq":1,"type":"stop"}`,
		"duplicate field":    "{\"seq\":1,\"type\":\"stop\",\"seq\":2}\n",
		"trailing object":    "{\"seq\":1,\"type\":\"stop\"} {}\n",
		"unknown field":      "{\"seq\":1,\"type\":\"stop\",\"extra\":1}\n",
		"terminal payload":   "{\"seq\":1,\"type\":\"stop\",\"text\":\"x\"}\n",
		"wrong type":         "{\"seq\":\"x\",\"type\":\"stop\"}\n",
		"negative sequence":  "{\"seq\":-1,\"type\":\"stop\"}\n",
		"null payload":       "{\"seq\":1,\"type\":\"delta\",\"text\":null}\n",
		"empty delta":        "{\"seq\":1,\"type\":\"delta\",\"text\":\"\"}\n",
		"missing delta":      "{\"seq\":1,\"type\":\"delta\"}\n",
		"missing replacement":"{\"seq\":1,\"type\":\"proposal\",\"path\":\"README.md\"}\n",
		"invalid UTF-8":      "{\"seq\":1,\"type\":\"delta\",\"text\":\"\xff\"}\n",
		"oversize":           strings.Repeat(" ", maxFrameBytes) + "\n",
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := readFrame(bufio.NewReaderSize(strings.NewReader(input), maxFrameBytes))
			if !errors.Is(err, ErrInvalidFrame) {
				t.Fatalf("want invalid frame, got %v", err)
			}
		})
	}
}

func TestReadFrameAcceptsEmptyReplacement(t *testing.T) {
	got, err := readFrame(bufio.NewReader(strings.NewReader("{\"seq\":1,\"type\":\"proposal\",\"path\":\"README.md\",\"replacement\":\"\"}\r\n")))
	if err != nil || got.Kind != "proposal" || got.Replacement != "" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestReadFrameRequiresProviderTerminal(t *testing.T) {
	_, err := readFrame(bufio.NewReader(strings.NewReader("")))
	if !errors.Is(err, ErrMissingTerminal) {
		t.Fatalf("want missing terminal, got %v", err)
	}
}
