package sessionmodel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
)

// The first frame is one JSON string, including escapes. A control frame is
// a short exact command, not JSON and never parsed as shell input.
const maxQuotedPrompt = 6*MaxInputBytes + 2
const maxControlLine = 128

var (
	ErrDialogue     = errors.New("provider session dialogue stopped before confirmation")
	ErrDelivery     = errors.New("could not deliver provider preview or completion")
	ErrCommitReport = errors.New("could not deliver the local commit receipt; inspect the operation ID")
)

type DialogueNotice struct {
	Kind       string          `json:"kind"`
	Preview    *PreviewView    `json:"preview,omitempty"`
	Completion *CompletionView `json:"completion,omitempty"`
	Turn       *contracts.Turn `json:"turn,omitempty"`
	Confirm    string          `json:"confirm,omitempty"`
}

// Dialogue supplies the named-session CLI with a single bounded, explicit
// exchange. It does not stream partial model output to the terminal. If a
// preview or completion could not be delivered, the following action is
// unavailable even if stdin already contains another frame.
func (h *Host) Dialogue(ctx context.Context, plan Plan, input io.Reader, output io.Writer) error {
	if plan.UserText != "" || input == nil || output == nil {
		return ErrDialogue
	}
	if closer, ok := input.(io.Closer); ok {
		stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
		defer stop()
	}
	r := bufio.NewReader(input)
	line, err := readDialogueLine(ctx, r, maxQuotedPrompt)
	if err != nil {
		return err
	}
	if len(line) < 2 || line[0] != '"' || !utf8.Valid(line) || json.Unmarshal(line, &plan.UserText) != nil {
		return ErrDialogue
	}
	p, err := h.Prepare(ctx, plan)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(output)
	view := p.View()
	send := "send " + view.Seal
	if err := enc.Encode(DialogueNotice{Kind: "preview", Preview: &view, Confirm: send}); err != nil {
		return ErrDelivery
	}
	line, err = readDialogueLine(ctx, r, maxControlLine)
	if err != nil {
		return err
	}
	if !bytes.Equal(line, []byte(send)) {
		return ErrConsent
	}
	completed, err := h.Send(ctx, p, Consent{AllowSend: true, Seal: view.Seal}, nil)
	if err != nil {
		return err
	}
	full := completed.View()
	commit := "commit " + string(full.OperationID)
	if err := enc.Encode(DialogueNotice{Kind: "completion", Completion: &full, Confirm: commit}); err != nil {
		return ErrDelivery
	}
	line, err = readDialogueLine(ctx, r, maxControlLine)
	if err != nil {
		return err
	}
	if !bytes.Equal(line, []byte(commit)) {
		return ErrCommit
	}
	t, err := h.Commit(ctx, completed, true)
	if err != nil {
		return err
	}
	if err := enc.Encode(DialogueNotice{Kind: "committed", Turn: &t}); err != nil {
		return ErrCommitReport
	}
	return nil
}

func readDialogueLine(ctx context.Context, input *bufio.Reader, limit int) ([]byte, error) {
	line := make([]byte, 0, min(256, limit))
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b, err := input.ReadByte()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, ErrDialogue
		}
		if b == '\n' {
			line = bytes.TrimSuffix(line, []byte{'\r'})
			if len(line) > limit {
				return nil, ErrDialogue
			}
			return line, nil
		}
		if len(line) == limit {
			if b != '\r' {
				return nil, ErrDialogue
			}
		} else if len(line) > limit {
			return nil, ErrDialogue
		}
		line = append(line, b)
	}
}
