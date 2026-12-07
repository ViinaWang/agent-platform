package sendreview

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
)

func FixtureRoute() Route {
	return Route{Endpoint: "https://fixture.invalid/v1/chat/completions",
		Model: "offline-fixture", MaxCompletionTokens: 256}
}

const (
	FixtureNormal = ""
	FixtureWaitForCancel = "cancel"
	FixtureStaleOnCommit = "stale"
)

type fixtureTurn struct{ user, assistant string }
type fixtureSession struct {
	title string
	turns []fixtureTurn
}
type fixtureOperation struct {
	plan Preview
	sent, committed bool
	answer Answer
}

// Fixture is from-scratch memory data. It has no filesystem, network,
// credential, sessionstore, or attachment dependency.
type Fixture struct {
	mu sync.Mutex
	scenario string
	sessions map[string]*fixtureSession
	active *fixtureOperation
}

func NewFixture(scenario string) *Fixture {
	return &Fixture{
		scenario: scenario,
		sessions: map[string]*fixtureSession{
			"research": {title: "Research fixture", turns: []fixtureTurn{
				{user: "Research question. 你好。", assistant: "A committed research answer."},
				{user: "First follow-up.", assistant: "Second committed answer. 已保存。"},
			}},
			"build": {title: "Build fixture", turns: []fixtureTurn{
				{user: "How is the build?", assistant: "A committed build answer."},
			}},
		},
	}
}

func (f *Fixture) List(ctx context.Context) ([]Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]Session, 0, len(f.sessions))
	for _, id := range []string{"research", "build"} {
		s := f.sessions[id]
		out = append(out, Session{ID: id, Title: s.title, Revision: uint64(len(s.turns))})
	}
	return out, nil
}

var errFixtureBinding = errors.New("invalid or expired local fixture binding")

func (f *Fixture) Preview(ctx context.Context, r Request) (Preview, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Preview{}, err
	}
	s, ok := f.sessions[r.SessionID]
	var model Model
	if !ok || !model.BeginPreview(r, Session{ID: r.SessionID, Revision: uint64(len(s.turns))}, FixtureRoute()) {
		return Preview{}, errFixtureBinding
	}
	p := Preview{Request: r, Seal: rand.Text()}
	if !r.NoHistory {
		for i := r.First; i <= r.Last; i++ {
			t := s.turns[i-1]
			p.History = append(p.History, Message{i, "user", t.user}, Message{i, "assistant", t.assistant})
		}
	}
	if !exactHistory(p) {
		return Preview{}, errFixtureBinding
	}
	copy := p
	copy.History = append([]Message(nil), p.History...)
	f.active = &fixtureOperation{plan: copy}
	return p, nil
}

func (f *Fixture) Send(ctx context.Context, seal string, onDelta func(string) error) (Answer, error) {
	f.mu.Lock()
	op := f.active
	if op == nil || op.plan.Seal != seal || op.sent {
		f.mu.Unlock()
		return Answer{Phase: Failed, Seal: seal}, errFixtureBinding
	}
	op.sent = true
	r := op.plan.Request
	if f.sessions[r.SessionID].revision() != r.ExpectedRevision {
		f.mu.Unlock()
		return Answer{Phase: Stale, Seal: seal}, nil
	}
	f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Answer{Phase: Cancelled, Seal: seal}, err
	}
	const first = "Offline fixture answer. "
	const second = "这只是本地模拟。"
	if onDelta != nil {
		if err := onDelta(first); err != nil {
			return Answer{Phase: Uncertain, Seal: seal}, err
		}
	}
	if f.scenario == FixtureWaitForCancel {
		<-ctx.Done()
		return Answer{Phase: Cancelled, Seal: seal}, ctx.Err()
	}
	if onDelta != nil {
		if err := onDelta(second); err != nil {
			return Answer{Phase: Uncertain, Seal: seal}, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Answer{Phase: Cancelled, Seal: seal}, err
	}
	if f.active != op {
		return Answer{Phase: Stale, Seal: seal}, nil
	}
	op.answer = Answer{Phase: Complete, Seal: seal, Receipt: rand.Text(), Text: first + second}
	return op.answer, nil
}

func (s *fixtureSession) revision() uint64 { return uint64(len(s.turns)) }

func (f *Fixture) Commit(ctx context.Context, receipt string) (CommitResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	op := f.active
	if op == nil || receipt == "" || op.answer.Receipt != receipt {
		return CommitResult{}, errFixtureBinding
	}
	r := op.plan.Request
	c := CommitResult{Phase: Failed, Seal: op.plan.Seal, Receipt: receipt, SessionID: r.SessionID}
	if err := ctx.Err(); err != nil {
		return c, err
	}
	if op.committed || op.answer.Phase != Complete {
		return c, errFixtureBinding
	}
	op.committed = true
	session := f.sessions[r.SessionID]
	if session.revision() != r.ExpectedRevision || f.scenario == FixtureStaleOnCommit {
		c.Phase = Stale
		return c, nil
	}
	if len(session.turns) >= 32 {
		return c, errFixtureBinding
	}
	session.turns = append(session.turns, fixtureTurn{user: r.UserText, assistant: op.answer.Text})
	c.Phase, c.Revision = Committed, session.revision()
	return c, nil
}
