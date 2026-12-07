// Package sessionview holds a read-only projection of committed session
// history. A streaming preview is intentionally separate from that history.
package sessionview

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/demo"
)

const (
	SessionLimit = 8
	TurnLimit = 8
	TextLimit = 768
)

type ID string

type Summary struct {
	ID ID
	Title string
	Revision uint64
}

type ReadResult struct {
	State string
	Name string
	Bytes int
}

type Turn struct {
	SessionID ID
	Revision uint64
	OperationID string
	UserText string
	AssistantText string
	ReviewReceiptRef string
	Read ReadResult
}

type ListPage struct {
	Sessions []Summary
	Next string
}

type TurnPage struct {
	SessionID ID
	Revision uint64 // latest committed revision at the source
	Turns []Turn
	Next uint64 // last displayed revision when another page exists; zero otherwise
}

type Kind string

const (
	List Kind = "list"
	Load Kind = "load"
)

type Ticket struct {
	serial uint64
	Kind Kind
	Cursor string
	Session ID
	After uint64
}

type PreviewState string

const (
	Live PreviewState = "streaming"
	Interrupted PreviewState = "interrupted"
	Finished PreviewState = "finished"
)

type Preview struct {
	State PreviewState
	tail demo.Tail
	token uint64
}

func (p *Preview) Text() string { return p.tail.String() }
func (p *Preview) Clipped() bool { return p.tail.Clipped() }

type Model struct {
	serial uint64
	request Ticket
	SessionList ListPage
	Selected Summary
	History TurnPage
	Loaded bool
	LoadFailed bool
	Preview Preview
}

func (m *Model) begin(t Ticket) Ticket {
	m.serial++
	t.serial = m.serial
	m.request = t
	m.LoadFailed = false
	m.Loaded = false
	m.History = TurnPage{}
	m.Preview = Preview{}
	return t
}

func (m *Model) BeginList(cursor string) Ticket {
	m.Selected = Summary{}
	m.SessionList = ListPage{}
	return m.begin(Ticket{Kind: List, Cursor: cursor})
}

func (m *Model) BeginRead(id ID, after uint64) (Ticket, bool) {
	for _, row := range m.SessionList.Sessions {
		if row.ID != id {
			continue
		}
		m.Selected = row
		return m.begin(Ticket{Kind: Load, Session: id, After: after}), true
	}
	return Ticket{}, false
}

func (m *Model) Pending() bool { return m.request.Kind != "" }

func (m *Model) accept(t Ticket) bool {
	if t.serial == 0 || t != m.request {
		return false
	}
	m.request = Ticket{}
	return true
}

func (m *Model) Fail(t Ticket) {
	if m.accept(t) {
		m.LoadFailed = true
	}
}

func (m *Model) LandList(t Ticket, p ListPage) {
	if t.Kind != List || !m.accept(t) {
		return
	}
	if len(p.Sessions) > SessionLimit || len(p.Next) > 512 || (p.Next != "" && p.Next == t.Cursor) {
		m.LoadFailed = true
		return
	}
	out := ListPage{Next: p.Next, Sessions: make([]Summary, 0, len(p.Sessions))}
	seen := make(map[ID]bool)
	for _, row := range p.Sessions {
		if row.ID == "" || len(row.ID) > 128 || !utf8.ValidString(string(row.ID)) || seen[row.ID] {
			m.LoadFailed = true
			return
		}
		seen[row.ID] = true
		row.Title = Display(row.Title, 48)
		if strings.TrimSpace(row.Title) == "" {
			row.Title = "(untitled session)"
		}
		out.Sessions = append(out.Sessions, row)
	}
	m.SessionList = out
}

func (m *Model) LandRead(t Ticket, p TurnPage) {
	if t.Kind != Load || !m.accept(t) {
		return
	}
	out := TurnPage{SessionID: p.SessionID, Revision: p.Revision, Next: p.Next, Turns: make([]Turn, 0, TurnLimit)}
	if p.SessionID != t.Session || len(p.Turns) > TurnLimit || p.Revision < t.After {
		m.LoadFailed = true
		return
	}
	last := t.After
	for _, turn := range p.Turns {
		if turn.SessionID != t.Session || turn.Revision <= last || turn.Revision > p.Revision {
			m.LoadFailed = true
			return
		}
		last = turn.Revision
		turn.UserText = Display(turn.UserText, TextLimit)
		turn.AssistantText = Display(turn.AssistantText, TextLimit)
		turn.ReviewReceiptRef = Display(turn.ReviewReceiptRef, 160)
		turn.OperationID = "" // not presented or needed after the validated read
		turn.Read.Name = Display(turn.Read.Name, 96)
		switch turn.Read.State {
		case "":
			turn.Read = ReadResult{}
		case "completed":
			if turn.Read.Bytes < 0 {
				turn.Read = ReadResult{State: "unavailable"}
			}
		case "refused":
			turn.Read.Bytes = 0
		default:
			turn.Read = ReadResult{State: "unavailable"}
		}
		out.Turns = append(out.Turns, turn)
	}
	if (p.Next == 0 && last != p.Revision) ||
		(p.Next != 0 && (p.Next != last || last <= t.After || last >= p.Revision)) {
		m.LoadFailed = true
		return
	}
	m.History, m.Loaded = out, true
}

func (m *Model) BeginPreview() (uint64, bool) {
	if !m.Loaded || m.Pending() || m.Preview.State == Live {
		return 0, false
	}
	m.serial++
	m.Preview = Preview{State: Live, token: m.serial}
	return m.serial, true
}

func (m *Model) PreviewDelta(token uint64, text string) {
	if m.Preview.State == Live && m.Preview.token == token {
		m.Preview.tail.Add(Display(text, TextLimit))
	}
}

func (m *Model) EndPreview(token uint64, how PreviewState) {
	if m.Preview.State == Live && m.Preview.token == token && (how == Interrupted || how == Finished) {
		m.Preview.State = how
	}
}

// Display preserves CJK and ordinary line breaks while rendering control and
// formatting characters literally. It never treats input as markup or links.
func Display(text string, limit int) string {
	var b strings.Builder
	for _, r := range text {
		if limit <= 0 {
			b.WriteString(" … [preview clipped]")
			break
		}
		limit--
		if unicode.IsGraphic(r) || r == '\n' {
			b.WriteRune(r)
		} else {
			q := strconv.QuoteRune(r)
			b.WriteString(q[1 : len(q)-1])
		}
	}
	return b.String()
}
