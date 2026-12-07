package sessionview

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func readyModel(t *testing.T) Model {
	t.Helper()
	m := Model{}
	list, err := (Fixture{}).List(t.Context(), "", SessionLimit)
	if err != nil {
		t.Fatal(err)
	}
	m.LandList(m.BeginList(""), list)
	return m
}

func open(t *testing.T, m *Model, id ID, after uint64) Ticket {
	t.Helper()
	ticket, ok := m.BeginRead(id, after)
	if !ok {
		t.Fatalf("could not open %s", id)
	}
	return ticket
}

func read(t *testing.T, id ID) TurnPage {
	t.Helper()
	p, err := (Fixture{}).Read(t.Context(), id, 0, TurnLimit)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSessionSwitchRejectsStaleGenerationAndOtherSession(t *testing.T) {
	m := readyModel(t)
	old := open(t, &m, "research", 0)
	newer := open(t, &m, "builds", 0)
	m.LandRead(old, read(t, "research"))
	m.Fail(old)
	if m.Loaded || m.LoadFailed || !m.Pending() || len(m.History.Turns) != 0 {
		t.Fatal("an earlier session leaked into the new view")
	}
	m.LandRead(newer, read(t, "builds"))
	if !m.Loaded || m.History.SessionID != "builds" || m.History.Turns[0].AssistantText != "Saved build summary. 构建完成。" {
		t.Fatalf("loaded %+v", m.History)
	}
	reopened := open(t, &m, "builds", 0)
	m.LandRead(reopened, read(t, "research"))
	if m.Loaded || !m.LoadFailed || len(m.History.Turns) > 0 {
		t.Fatal("cross-session source reply accepted")
	}
}

func TestPreviewCannotBecomeSavedTurn(t *testing.T) {
	m := readyModel(t)
	m.LandRead(open(t, &m, "research", 0), read(t, "research"))
	for _, end := range []PreviewState{Interrupted, Finished} {
		token, ok := m.BeginPreview()
		if !ok {
			t.Fatal("preview did not start")
		}
		m.PreviewDelta(token, strings.Repeat("试", 512)+"未保存")
		m.EndPreview(token, end)
		m.PreviewDelta(token, "late or repeated")
		if !m.Preview.Clipped() || utf8.RuneCountInString(m.Preview.Text()) != 512 ||
			!strings.HasSuffix(m.Preview.Text(), "未保存") || m.Preview.State != end ||
			m.History.Revision != 2 || len(m.History.Turns) != 2 {
			t.Fatal("a preview escaped its cap, or changed committed history")
		}
		reopened := open(t, &m, "research", 0)
		m.PreviewDelta(token, "late after reopen")
		m.LandRead(reopened, read(t, "research"))
		if m.Preview.Text() != "" || m.Preview.State != "" || m.History.Turns[0].UserText != "Show the saved note. 你好，世界。" ||
			m.History.Turns[0].Read.State != "completed" || m.History.Turns[1].ReviewReceiptRef == "" {
			t.Fatal("reopen lost saved content or restored a transient preview")
		}
	}
}

func TestMalformedPageDoesNotPartiallyRender(t *testing.T) {
	for _, mutate := range []func(*TurnPage){
		func(p *TurnPage) { p.Next = 1 },
		func(p *TurnPage) { p.Turns[1].Revision = p.Turns[0].Revision },
		func(p *TurnPage) { p.Turns[1].SessionID = "builds" },
		func(p *TurnPage) { p.Revision++ },
		func(p *TurnPage) { p.Turns = make([]Turn, TurnLimit+1) },
	} {
		m := readyModel(t)
		p := read(t, "research")
		mutate(&p)
		m.LandRead(open(t, &m, "research", 0), p)
		if !m.LoadFailed || m.Loaded || len(m.History.Turns) != 0 {
			t.Fatalf("malformed result rendered: %+v", p)
		}
	}
}

func TestValidPageAndDefensiveCopy(t *testing.T) {
	m := readyModel(t)
	first := read(t, "research")
	first.Turns, first.Next = first.Turns[:1], 1
	m.LandRead(open(t, &m, "research", 0), first)
	first.Turns[0].UserText = "mutated input slice"
	if !m.Loaded || m.History.Next != 1 || !strings.HasSuffix(m.History.Turns[0].UserText, "你好，世界。") {
		t.Fatal("first page did not retain its own data")
	}
	p, err := (Fixture{}).Read(t.Context(), "research", m.History.Next, 1)
	if err != nil {
		t.Fatal(err)
	}
	m.LandRead(open(t, &m, "research", m.History.Next), p)
	if !m.Loaded || m.History.Next != 0 || m.History.Turns[0].Revision != 2 {
		t.Fatal("next page not tied to the prior cursor")
	}
}

func TestInertDisplayAndPreviewBound(t *testing.T) {
	got := Display("你好\n\u202e\u001b**<[x](https://example.test)>**", 80)
	if got != "你好\n\\u202e\\x1b**<[x](https://example.test)>**" {
		t.Fatalf("unexpected display %q", got)
	}
	got = Display("甲乙丙", 2)
	if got != "甲乙 … [preview clipped]" || !utf8.ValidString(got) {
		t.Fatalf("invalid clipping: %q", got)
	}
}
