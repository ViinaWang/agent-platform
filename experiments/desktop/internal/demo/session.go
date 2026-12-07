// Package demo is a deterministic, single-owner UI fixture. It is not a
// protocol adapter, permission store, or authority to execute an operation.
package demo

import "strings"

const TailRunes = 512

type Phase string

const (
	Ready    Phase = "Ready"
	Running  Phase = "Streaming"
	Waiting  Phase = "Approval needed"
	Done     Phase = "Completed"
	Denied   Phase = "Declined"
	Canceled Phase = "Canceled"
)

// A ring of Unicode code points bounds both copying and retained memory.
// The transcript intentionally does not promise grapheme-cluster boundaries.
type tail struct {
	data    [TailRunes]rune
	pos     int
	size    int
	clipped bool
}

func (t *tail) add(s string) {
	for _, r := range s {
		t.data[t.pos] = r
		t.pos = (t.pos + 1) % len(t.data)
		if t.size < len(t.data) {
			t.size++
		} else {
			t.clipped = true
		}
	}
}

func (t *tail) String() string {
	if t.size < len(t.data) {
		return string(t.data[:t.size])
	}
	var b strings.Builder
	for i := range t.size {
		b.WriteRune(t.data[(t.pos+i)%len(t.data)])
	}
	return b.String()
}

type Session struct {
	phase Phase
	tail  tail
	steps int
}

func (s *Session) Phase() Phase {
	if s.phase == "" {
		return Ready
	}
	return s.phase
}

func (s *Session) Text() string { return s.tail.String() }

func (s *Session) Clipped() bool { return s.tail.clipped }

func (s *Session) Start() bool {
	if s.Phase() == Running || s.Phase() == Waiting {
		return false
	}
	*s = Session{phase: Running}
	return true
}

// Tick consumes exactly one deterministic delta. Nothing advances while a
// decision is pending, even when an already-scheduled timer fires.
func (s *Session) Tick() {
	if s.phase != Running {
		return
	}
	switch s.steps {
	case 0:
		s.tail.add("Reading the demo fixture. ")
	case 1:
		s.tail.add("你好，世界。")
		s.phase = Waiting
	case 2:
		s.tail.add(strings.Repeat("sample ", 96) + "\nAllowed (simulation only).")
	case 3:
		s.tail.add("\nFinished.")
		s.phase = Done
	}
	s.steps++
}

func (s *Session) Decide(allow bool) {
	if s.phase != Waiting {
		return
	}
	if allow {
		s.phase = Running
	} else {
		s.phase = Denied
	}
}

func (s *Session) Cancel() {
	if s.phase == Running || s.phase == Waiting {
		s.phase = Canceled
	}
}
