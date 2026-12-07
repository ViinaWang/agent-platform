// Package contract defines the experimental M0 run-event format.
package contract

import "fmt"

const Version = 1

type Kind string

const (
	Started   Kind = "run.started"
	Delta     Kind = "run.delta"
	Completed Kind = "run.completed"
	Canceled  Kind = "run.canceled"
	Failed    Kind = "run.failed"
)

// Event IDs and sequence numbers are scoped to one stream, not globally unique.
type Event struct {
	Version int    `json:"version"`
	RunID   string `json:"run_id"`
	Seq     uint64 `json:"seq"`
	Kind    Kind   `json:"kind"`
	Text    string `json:"text,omitempty"`
}

func (k Kind) Terminal() bool {
	return k == Completed || k == Canceled || k == Failed
}

func (e Event) Validate() error {
	if e.Version != Version || e.RunID == "" || e.Seq == 0 {
		return fmt.Errorf("invalid event envelope: version=%d run=%q seq=%d", e.Version, e.RunID, e.Seq)
	}
	switch e.Kind {
	case Started, Completed, Canceled:
		if e.Text != "" {
			return fmt.Errorf("%s must have no text", e.Kind)
		}
	case Delta, Failed:
		if e.Text == "" {
			return fmt.Errorf("%s requires text", e.Kind)
		}
	default:
		return fmt.Errorf("unknown event kind %q", e.Kind)
	}
	return nil
}

// Stream checks ordering incrementally. A rejected event does not change state.
// Stream is single-owner; followups must not add concurrent mutation by callers.
type Stream struct {
	id       string
	seq      uint64
	terminal bool
}

func (s *Stream) Accept(e Event) error {
	if err := e.Validate(); err != nil {
		return err
	}
	if s.terminal || e.Seq != s.seq+1 {
		return fmt.Errorf("event after terminal or out of sequence: %d", e.Seq)
	}
	if s.seq == 0 {
		if e.Kind != Started {
			return fmt.Errorf("first event must start a run")
		}
	} else if e.RunID != s.id || e.Kind == Started {
		return fmt.Errorf("unexpected run identity or duplicate start")
	}
	s.id, s.seq, s.terminal = e.RunID, e.Seq, e.Kind.Terminal()
	return nil
}

func (s *Stream) Complete() bool { return s.terminal }
