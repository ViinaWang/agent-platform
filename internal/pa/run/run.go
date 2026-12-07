// Package run owns the headless, mock-only PA execution loop.
package run

import (
	"context"
	"errors"
	"fmt"

	"github.com/ViinaWang/agent-platform/internal/contract"
)

type Script struct {
	Chunks []string
	// Wait is optional and may return an injected error. It receives the
	// zero-based chunk index and must respect ctx.
	Wait func(ctx context.Context, index int) error
}

// Demo returns a repeatable fixture; the seed rotates the output chunks.
func Demo(seed uint64) Script {
	chunks := []string{"Inspecting documentation.", "Reviewing the sample.", "Drafting a summary."}
	i := int(seed % uint64(len(chunks)))
	return Script{Chunks: append(append([]string(nil), chunks[i:]...), chunks[:i]...)}
}

// Execute sends events synchronously, so a slow sink applies backpressure
// without a growing queue. A broken sink aborts instead of fabricating a
// terminal event it cannot deliver. A successfully delivered cancellation
// is also returned as a context error to the caller.
func Execute(ctx context.Context, id string, script Script, emit func(contract.Event) error) error {
	if emit == nil {
		return errors.New("nil event sink")
	}
	var stream contract.Stream
	var seq uint64
	send := func(kind contract.Kind, text string) error {
		seq++
		e := contract.Event{Version: contract.Version, RunID: id, Seq: seq, Kind: kind, Text: text}
		if err := stream.Accept(e); err != nil {
			return err
		}
		return emit(e)
	}
	if err := send(contract.Started, ""); err != nil {
		return err
	}
	cancel := func() error {
		cause := ctx.Err()
		if err := send(contract.Canceled, ""); err != nil {
			return fmt.Errorf("write cancellation event: %w", err)
		}
		return cause
	}
	for i, chunk := range script.Chunks {
		if ctx.Err() != nil {
			return cancel()
		}
		if script.Wait != nil {
			waitErr := script.Wait(ctx, i)
			if ctx.Err() != nil {
				return cancel()
			}
			if waitErr != nil {
				return errors.Join(waitErr, send(contract.Failed, "mock fixture interrupted"))
			}
		}
		if chunk == "" {
			return errors.Join(fmt.Errorf("empty mock chunk at index %d", i), send(contract.Failed, "invalid mock fixture"))
		}
		if err := send(contract.Delta, chunk); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return cancel()
	}
	return send(contract.Completed, "")
}
