package run

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"sync"

	"github.com/ViinaWang/agent-platform/internal/contract"
)

type Decision string

const (
	Approve Decision = "approve"
	Reject  Decision = "reject"
	Suspend Decision = "suspend"
)

// Proposal is untrusted model-supplied data scoped to a run and a provider
// frame. The host owns workspace identity, snapshot/diff, approval and any
// permission checks. Nothing in the runner reads or writes that workspace.
type Proposal struct {
	RunID       string
	Frame       uint64
	Path        string
	Replacement string
}

// Host must honor context cancellation. Return only an approval decision;
// approving here does not execute a change. Applying an approval is a
// separate host operation and must revalidate the exact approved snapshot.
type Host interface {
	Propose(context.Context, Proposal) (Decision, error)
}

type Phase string

const (
	Streaming Phase = "streaming"
	Finished  Phase = "finished"
	Cancelled Phase = "cancelled"
	Failed    Phase = "failed"
	Suspended Phase = "suspended"
)

type Result struct {
	Phase        Phase
	LastDecision Decision
	LastFrame    uint64
}

var ErrProviderFailed = errors.New("provider reported failure")
var ErrHostRequired = errors.New("proposal requires a host")
var ErrHostDecision = errors.New("invalid host decision")

// ExecuteProvider drives a cancellable sequence of bounded, single-frame
// steps. A stop or suspension closes the provider and cannot deliver later
// frames. Suspended is an out-of-band result, not a v1 terminal event; no
// durable resume is implemented. A failed sink cannot receive a terminal.
func ExecuteProvider(ctx context.Context, id string, provider Provider, host Host, emit func(contract.Event) error) (Result, error) {
	if provider == nil || emit == nil {
		return Result{Phase: Failed}, errors.New("provider and output sink are required")
	}
	m := &machine{ctx: ctx, id: id, provider: provider, host: host, emit: emit, nextFrame: 1}
	defer m.close()
	for !m.done {
		if err := m.step(); err != nil {
			if !m.done {
				m.result.Phase, m.done = Failed, true
			}
			return m.result, err
		}
	}
	return m.result, nil
}

type machine struct {
	ctx      context.Context
	id       string
	provider Provider
	host     Host
	emit     func(contract.Event) error
	stream   contract.Stream
	eventSeq uint64

	body      io.ReadCloser
	reader    *bufio.Reader
	closeOnce sync.Once
	stopClose func() bool

	result    Result
	nextFrame uint64
	done      bool
}

func (m *machine) close() {
	if m.stopClose != nil {
		m.stopClose()
	}
	m.closeBody()
}

func (m *machine) closeBody() {
	if m.body != nil {
		m.closeOnce.Do(func() { _ = m.body.Close() })
	}
}

func (m *machine) send(kind contract.Kind, text string) error {
	m.eventSeq++
	event := contract.Event{Version: contract.Version, RunID: m.id, Seq: m.eventSeq, Kind: kind, Text: text}
	if err := m.stream.Accept(event); err != nil {
		return err
	}
	return m.emit(event)
}

func (m *machine) finish(phase Phase, kind contract.Kind, text string, cause error) error {
	m.done, m.result.Phase = true, phase
	if err := m.send(kind, text); err != nil {
		m.result.Phase = Failed
		return fmt.Errorf("write %s: %w", kind, err)
	}
	return cause
}

func (m *machine) cancel() error {
	return m.finish(Cancelled, contract.Canceled, "", m.ctx.Err())
}

func (m *machine) fail(message string, cause error) error {
	return m.finish(Failed, contract.Failed, message, cause)
}

// step is owned by one execution loop. Only the context callback may close
// the provider while Read is blocked; it never changes run state or emits.
func (m *machine) step() error {
	if m.result.Phase == "" {
		if err := m.send(contract.Started, ""); err != nil {
			return err
		}
		if m.ctx.Err() != nil {
			return m.cancel()
		}
		body, err := m.provider.Open(m.ctx)
		m.body = body
		if m.ctx.Err() != nil {
			return m.cancel()
		}
		if err != nil {
			return m.fail("provider could not open", err)
		}
		if body == nil {
			return m.fail("provider could not open", errors.New("provider returned a nil stream"))
		}
		m.reader = bufio.NewReaderSize(body, maxFrameBytes)
		m.stopClose = context.AfterFunc(m.ctx, m.closeBody)
		m.result.Phase = Streaming
		return nil
	}
	if m.ctx.Err() != nil {
		return m.cancel()
	}
	f, err := readFrame(m.reader)
	if m.ctx.Err() != nil {
		return m.cancel()
	}
	if err != nil {
		return m.fail("invalid or incomplete provider stream", err)
	}
	if f.Seq != m.nextFrame {
		return m.fail("out-of-order provider frame", fmt.Errorf("%w: expected sequence %d, got %d", ErrInvalidFrame, m.nextFrame, f.Seq))
	}
	m.nextFrame++
	m.result.LastFrame = f.Seq
	switch f.Kind {
	case "delta":
		return m.send(contract.Delta, f.Text)
	case "proposal":
		return m.propose(f)
	case "stop":
		return m.finish(Finished, contract.Completed, "", nil)
	case "error":
		return m.fail("provider reported failure", ErrProviderFailed)
	default:
		return m.fail("invalid provider stream", ErrInvalidFrame)
	}
}

func (m *machine) propose(f frame) error {
	// This is a lexical guard only. The host must enforce containment and
	// validate the target against the actual workspace and OS.
	if !fs.ValidPath(f.Path) || f.Path == "." || strings.ContainsAny(f.Path, "\\:") ||
		strings.ContainsFunc(f.Path, func(r rune) bool { return r < 32 || r == 127 }) {
		return m.fail("proposal path is not repository-relative", ErrInvalidFrame)
	}
	if m.host == nil {
		return m.fail("proposal approval unavailable", ErrHostRequired)
	}
	decision, err := m.host.Propose(m.ctx, Proposal{RunID: m.id, Frame: f.Seq, Path: f.Path, Replacement: f.Replacement})
	if m.ctx.Err() != nil {
		return m.cancel()
	}
	if err != nil {
		return m.fail("proposal host failed", err)
	}
	switch decision {
	case Approve, Reject:
		m.result.LastDecision = decision
		return nil
	case Suspend:
		m.result.LastDecision = decision
		m.result.Phase, m.done = Suspended, true
		return nil
	default:
		return m.fail("invalid proposal decision", ErrHostDecision)
	}
}
