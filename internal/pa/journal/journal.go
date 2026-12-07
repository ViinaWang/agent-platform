// Package journal stores immutable decision, intent and outcome markers. Its
// directory is private host storage, not part of the model-visible workspace.
package journal

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

type State string

const (
	Pending   State = "pending"
	Approved  State = "approved"
	Rejected  State = "rejected"
	Uncertain State = "uncertain"
	Applied   State = "applied"
	Stale     State = "stale"
)

var (
	ErrConflict = errors.New("operation already recorded or bound differently")
	ErrCorrupt  = errors.New("incomplete or inconsistent journal; inspect manually")
)

type Log struct{ root *os.Root }

func Open(dir string) (*Log, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &Log{root: r}, nil
}

func (l *Log) Close() error { return l.root.Close() }

func valid(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == 64 && err == nil && strings.ToLower(s) == s
}

// The exclusive open claims a transition even if its writer dies immediately.
// A partial marker is never taken as permission to retry an effect.
func (l *Log) record(id, bind, suffix string, state State) error {
	if !valid(id) || !valid(bind) {
		return ErrConflict
	}
	f, err := l.root.OpenFile(id+suffix, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, fs.ErrExist) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(f, string(state)+" "+bind+"\n")
	syncErr := f.Sync()
	return errors.Join(writeErr, syncErr, f.Close())
}

func (l *Log) read(id, bind, suffix string) (State, error) {
	f, err := l.root.Open(id+suffix)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 100))
	if err != nil {
		return "", err
	}
	s, rest, ok := strings.Cut(string(b), " ")
	if !ok || len(rest) != 65 || !strings.HasSuffix(rest, "\n") || !valid(rest[:64]) {
		return "", ErrCorrupt
	}
	if rest[:64] != bind {
		return "", ErrConflict
	}
	return State(s), nil
}

func (l *Log) Status(id, bind string) (State, error) {
	if !valid(id) || !valid(bind) {
		return Uncertain, ErrConflict
	}
	// Read oldest to newest. Seeing a later transition without its predecessor
	// can mean a concurrent writer; report uncertainty rather than authorize it.
	d, e1 := l.read(id, bind, ".decision")
	i, e2 := l.read(id, bind, ".intent")
	o, e3 := l.read(id, bind, ".outcome")
	if err := errors.Join(e1, e2, e3); err != nil {
		return Uncertain, err
	}
	switch {
	case d == "" && i == "" && o == "":
		return Pending, nil
	case (d == Approved || d == Rejected) && i == "" && o == "":
		return d, nil
	case d == Approved && i == Uncertain && o == "":
		return Uncertain, nil
	case d == Approved && i == Uncertain && (o == Applied || o == Stale):
		return o, nil
	default:
		return Uncertain, ErrCorrupt
	}
}

func (l *Log) transition(id, bind string, from State, suffix string, to State) error {
	s, err := l.Status(id, bind)
	if err != nil {
		return err
	}
	if s != from {
		return fmt.Errorf("%w: state is %s", ErrConflict, s)
	}
	return l.record(id, bind, suffix, to)
}

func (l *Log) Decide(id, bind string, approve bool) error {
	d := Rejected
	if approve {
		d = Approved
	}
	return l.transition(id, bind, Pending, ".decision", d)
}

func (l *Log) Begin(id, bind string) error {
	return l.transition(id, bind, Approved, ".intent", Uncertain)
}

// Finish must only be called by the successful claimant of Begin.
func (l *Log) Finish(id, bind string, outcome State) error {
	if outcome != Applied && outcome != Stale {
		return ErrConflict
	}
	return l.transition(id, bind, Uncertain, ".outcome", outcome)
}

// Inspect recovers the last recorded state using only a stable frame identity,
// even after the README has changed. It never grants permission to write.
func (l *Log) Inspect(id string) (State, error) {
	if !valid(id) {
		return Uncertain, ErrConflict
	}
	f, err := l.root.Open(id + ".decision")
	if errors.Is(err, fs.ErrNotExist) {
		return l.Status(id, strings.Repeat("0", 64))
	}
	if err != nil {
		return Uncertain, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 100))
	if err != nil {
		return Uncertain, err
	}
	_, rest, ok := strings.Cut(string(b), " ")
	if !ok || len(rest) != 65 || rest[64] != '\n' || !valid(rest[:64]) {
		return Uncertain, ErrCorrupt
	}
	return l.Status(id, rest[:64])
}
