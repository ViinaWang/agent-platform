package sendreview

import (
	"errors"
	"strings"
	"testing"
)

func checkPlan(t *testing.T, fixture *Fixture, first, last uint64, prompt string) (Model, Session) {
	t.Helper()
	list, err := fixture.List(t.Context())
	if err != nil || len(list) < 1 {
		t.Fatalf("reading sessions: %v", err)
	}
	row := list[0]
	r := Request{row.ID, row.Revision, first, last, first == 0 && last == 0, prompt, FixtureRoute()}
	var m Model
	if !m.BeginPreview(r, row, FixtureRoute()) {
		t.Fatal("valid draft was rejected")
	}
	p, err := fixture.Preview(t.Context(), r)
	m.LandPreview(p, err)
	if m.Phase != Ready {
		t.Fatalf("exact preview was rejected: %v", err)
	}
	return m, row
}

func TestSelectedHistoryThenExplicitCommitThenNextTurn(t *testing.T) {
	f := NewFixture(FixtureNormal)
	m, row := checkPlan(t, f, 1, 2, "A new prompt. 请保留。")
	if len(m.Plan.History) != 4 || m.Plan.History[0].Role != "user" ||
		m.Plan.History[0].Text != "Research question. 你好。" || m.Plan.History[3].Text != "Second committed answer. 已保存。" {
		t.Fatal("saved role order or exact text changed")
	}
	if _, ok := m.BeginCommit(); ok {
		t.Fatal("commit without send")
	}
	seal, ok := m.BeginSend()
	if !ok {
		t.Fatal("explicit send refused")
	}
	if _, again := m.BeginSend(); again {
		t.Fatal("send replay")
	}
	answer, err := f.Send(t.Context(), seal, func(s string) error { m.LandDelta(seal, s); return nil })
	m.LandAnswer(answer, err)
	if live, _ := f.List(t.Context()); m.Phase != Complete || live[0].Revision != row.Revision || m.StreamingText != "" {
		t.Fatal("completed text silently committed or partial stream remained")
	}
	receipt, ok := m.BeginCommit()
	if !ok {
		t.Fatal("complete answer not offered explicit commit")
	}
	r, err := f.Commit(t.Context(), receipt)
	m.LandCommit(r, err)
	if _, ok := m.BeginCommit(); ok || m.Phase != Committed || m.Commit.Revision != 3 {
		t.Fatal("commit was not a single confirmed revision advance")
	}
	if _, err := f.Commit(t.Context(), receipt); err == nil {
		t.Fatal("fixture accepted a repeated commit")
	}
	next, s := checkPlan(t, f, 2, 3, "Second prompt")
	if s.Revision != 3 || next.Plan.History[2].Text != "A new prompt. 请保留。" ||
		next.Plan.History[3].Text != answer.Text {
		t.Fatal("next selected send did not reflect the newly committed pair")
	}
}

func TestRejectsWrongPreviewRangeRoleRouteOrAggregateSize(t *testing.T) {
	row := Session{ID: "research", Revision: 3}
	for _, mutate := range []func(*Preview){
		func(p *Preview) { p.Request.Route.Endpoint = "https://other.invalid" },
		func(p *Preview) { p.Request.UserText += " changed" },
		func(p *Preview) { p.History[1].Role = "system" },
		func(p *Preview) { p.History[0].Revision = 2 },
		func(p *Preview) { p.History = p.History[:1] },
		func(p *Preview) { p.History[0].Text = strings.Repeat("x", MaxTextBytes) },
	} {
		r := Request{SessionID: row.ID, ExpectedRevision: row.Revision, First: 1, Last: 1,
			UserText: "draft", Route: FixtureRoute()}
		var m Model
		if !m.BeginPreview(r, row, FixtureRoute()) {
			t.Fatal("valid request rejected")
		}
		p := Preview{Request: r, Seal: "fixture", History: []Message{{1, "user", "a"}, {1, "assistant", "b"}}}
		mutate(&p)
		m.LandPreview(p, nil)
		if _, ok := m.BeginSend(); ok || m.Phase != Failed {
			t.Fatal("malformed or clipped preview could be sent")
		}
	}
	var m Model
	if m.BeginPreview(Request{SessionID: row.ID, ExpectedRevision: row.Revision, UserText: "draft", Route: FixtureRoute()}, row, FixtureRoute()) {
		t.Fatal("blank range silently selected no history")
	}
}

func TestCancellationAndInvalidCompletionNeverEnableCommit(t *testing.T) {
	for _, scenario := range []string{"cancel race", "wrong seal", "failed", "unknown", "oversize"} {
		f := NewFixture(FixtureNormal)
		m, _ := checkPlan(t, f, 0, 0, "manual prompt")
		seal, _ := m.BeginSend()
		m.LandDelta(seal, "partial answer")
		a := Answer{Phase: Complete, Seal: seal, Receipt: "valid-fixture-receipt", Text: "racing completed answer"}
		switch scenario {
		case "cancel race":
			m.CancelSend()
		case "wrong seal":
			a.Seal = "other"
		case "failed":
			a.Phase = Failed
		case "unknown":
			a.Phase = Uncertain
		case "oversize":
			a.Text = strings.Repeat("x", MaxAnswerBytes+1)
		}
		m.LandAnswer(a, nil)
		if _, ok := m.BeginCommit(); ok || m.StreamingText != "" || m.Answer.Receipt != "" {
			t.Fatalf("%s enabled commit or retained an answer", scenario)
		}
	}
}

func TestStaleAndUncertainCommitAreTerminal(t *testing.T) {
	for _, artificialError := range []bool{false, true} {
		f := NewFixture(FixtureStaleOnCommit)
		m, before := checkPlan(t, f, 0, 0, "manual prompt")
		seal, _ := m.BeginSend()
		a, err := f.Send(t.Context(), seal, nil)
		m.LandAnswer(a, err)
		receipt, _ := m.BeginCommit()
		out, err := f.Commit(t.Context(), receipt)
		want := Stale
		if artificialError {
			err = errors.New("response not confirmed")
			want = Uncertain
		}
		m.LandCommit(out, err)
		list, _ := f.List(t.Context())
		if again, ok := m.BeginCommit(); ok || again != "" || m.Phase != want || list[0].Revision != before.Revision {
			t.Fatal("stale or uncertain commit replayed or appended a turn")
		}
	}
}
