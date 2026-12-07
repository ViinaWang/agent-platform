// Package sendreview models a user-reviewed text-only send. It neither sends
// requests nor writes history itself; a source owns those separate actions.
package sendreview

import (
	"context"
	"errors"
	"math"
	"strings"
	"unicode/utf8"
)

const (
	MaxPairs = 8
	MaxTextBytes = 32 << 10
	MaxAnswerBytes = 32 << 10
)

type Route struct {
	Endpoint, Model string
	MaxCompletionTokens int
}

type Session struct {
	ID, Title string
	Revision uint64
}

type Request struct {
	SessionID string
	ExpectedRevision uint64
	First, Last uint64 // 1-based inclusive when history is selected
	NoHistory bool
	UserText string
	Route Route
}

type Message struct {
	Revision uint64
	Role, Text string
}

// ErrStalePreview lets a trusted source cleanly refuse a stale selection
// before any consent control exists.
var ErrStalePreview = errors.New("session revision changed before review")

type Preview struct {
	Request Request
	History []Message
	Seal string
}

type Phase string

const (
	Draft Phase = ""
	Previewing Phase = "previewing"
	Ready Phase = "ready"
	Sending Phase = "sending"
	Cancelling Phase = "cancelling"
	Complete Phase = "complete"
	Committing Phase = "committing"
	Committed Phase = "committed"
	Cancelled Phase = "cancelled"
	Failed Phase = "failed"
	Stale Phase = "stale"
	Uncertain Phase = "uncertain"
)

type Answer struct {
	Phase Phase
	Seal string
	Receipt string
	Text string
}

type CommitResult struct {
	Phase Phase
	Seal, Receipt, SessionID string
	Revision uint64
}

// Source owns the approved request identity. Send consumes a reviewed seal
// once; Commit requires the distinct completed-answer receipt. The view has
// no provider credentials or tool handle.
type Source interface {
	List(context.Context) ([]Session, error)
	Preview(context.Context, Request) (Preview, error)
	Send(context.Context, string, func(string) error) (Answer, error)
	Commit(context.Context, string) (CommitResult, error)
}

type Model struct {
	Phase Phase
	Request Request
	Plan Preview
	Answer Answer
	StreamingText string
	StreamClipped bool
	Commit CommitResult
}

func validText(s string, max int) bool {
	return len(s) <= max && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func validOpaque(s string) bool {
	if s == "" || len(s) > 512 {
		return false
	}
	for _, r := range s {
		if r < 33 || r > 126 {
			return false
		}
	}
	return true
}

func (r Request) pairCount() (uint64, bool) {
	if r.NoHistory {
		return 0, r.First == 0 && r.Last == 0
	}
	if r.First == 0 || r.First > r.Last || r.Last > r.ExpectedRevision || r.Last-r.First >= MaxPairs {
		return 0, false
	}
	return r.Last - r.First + 1, true
}

func (m *Model) BeginPreview(r Request, session Session, route Route) bool {
	_, history := r.pairCount()
	if m.Phase != Draft || !history || !validOpaque(r.SessionID) || r.SessionID != session.ID ||
		r.ExpectedRevision != session.Revision || r.ExpectedRevision == math.MaxUint64 ||
		r.Route != route || !strings.HasPrefix(route.Endpoint, "https://") ||
		route.Model == "" || route.MaxCompletionTokens < 1 ||
		strings.TrimSpace(r.UserText) == "" || !validText(r.UserText, MaxTextBytes) {
		return false
	}
	m.Request, m.Phase = r, Previewing
	return true
}

func (m *Model) LandPreview(p Preview, err error) {
	if m.Phase != Previewing {
		return
	}
	if errors.Is(err, ErrStalePreview) {
		m.Phase = Stale
		return
	}
	if err != nil || p.Request != m.Request || !validOpaque(p.Seal) || !exactHistory(p) {
		m.Phase = Failed
		return
	}
	p.History = append([]Message(nil), p.History...)
	m.Plan, m.Phase = p, Ready
}

func exactHistory(p Preview) bool {
	pairs, ok := p.Request.pairCount()
	if !ok || len(p.History) != 2*int(pairs) {
		return false
	}
	remaining := MaxTextBytes - len(p.Request.UserText)
	for i, msg := range p.History {
		role := "user"
		if i%2 != 0 {
			role = "assistant"
		}
		if msg.Role != role || msg.Revision != p.Request.First+uint64(i/2) || !validText(msg.Text, remaining) {
			return false
		}
		remaining -= len(msg.Text)
	}
	return true
}

func (m *Model) BeginSend() (string, bool) {
	if m.Phase != Ready {
		return "", false
	}
	m.Phase = Sending
	return m.Plan.Seal, true
}

func (m *Model) CancelSend() bool {
	if m.Phase != Sending {
		return false
	}
	m.Phase = Cancelling
	return true
}

func (m *Model) LandDelta(seal, text string) {
	if m.Phase == Sending && seal == m.Plan.Seal {
		if !m.StreamClipped && validText(text, MaxAnswerBytes-len(m.StreamingText)) {
			m.StreamingText += text
		} else {
			m.StreamClipped = true
		}
	}
}

func (m *Model) LandAnswer(a Answer, err error) {
	if m.Phase != Sending && m.Phase != Cancelling {
		return
	}
	m.StreamingText, m.StreamClipped = "", false
	if m.Phase == Cancelling {
		// Cancelling ends the view's ability to accept even a racing
		// completed response. It does not claim the request was retracted.
		m.Phase = Cancelled
		return
	}
	if a.Seal != m.Plan.Seal {
		m.Phase = Uncertain
		return
	}
	if a.Phase == Stale || a.Phase == Failed || a.Phase == Cancelled || a.Phase == Uncertain {
		m.Phase = a.Phase
		return
	}
	if err != nil || a.Phase != Complete || !validOpaque(a.Receipt) ||
		!validText(a.Text, MaxAnswerBytes) || strings.TrimSpace(a.Text) == "" {
		m.Phase = Uncertain
		return
	}
	m.Answer, m.Phase = a, Complete
}

func (m *Model) BeginCommit() (string, bool) {
	if m.Phase != Complete {
		return "", false
	}
	m.Phase = Committing
	return m.Answer.Receipt, true
}

func (m *Model) LandCommit(c CommitResult, err error) {
	if m.Phase != Committing {
		return
	}
	if err != nil || c.Seal != m.Plan.Seal || c.Receipt != m.Answer.Receipt || c.SessionID != m.Request.SessionID {
		m.Phase = Uncertain
	} else if c.Phase == Stale || c.Phase == Failed || c.Phase == Uncertain || c.Phase == Cancelled {
		m.Phase = c.Phase
	} else if c.Phase != Committed || c.Revision != m.Request.ExpectedRevision+1 {
		m.Phase = Uncertain
	} else {
		m.Commit, m.Phase = c, Committed
	}
}
