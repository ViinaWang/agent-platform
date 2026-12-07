package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sendreview"
	"github.com/egoist/mygo/ui"
)

const (
	sessionSendFixtureFlag = "--session-send-fixture"
	sessionSendCancelledFlag = "--session-send-cancel-fixture"
	sessionSendStaleFlag = "--session-send-stale-fixture"
)

func isSessionSendFixture(s string) bool {
	return s == sessionSendFixtureFlag || s == sessionSendCancelledFlag || s == sessionSendStaleFlag
}

func sessionSendScenario(s string) string {
	switch s {
	case sessionSendCancelledFlag:
		return sendreview.FixtureWaitForCancel
	case sessionSendStaleFlag:
		return sendreview.FixtureStaleOnCommit
	default:
		return sendreview.FixtureNormal
	}
}

type sessionSendAction string

const (
	sendList sessionSendAction = "list"
	sendPreview sessionSendAction = "preview"
	sendDispatch sessionSendAction = "send"
	sendCommit sessionSendAction = "commit"
)

type sessionSendReply struct {
	lease homeLease
	action sessionSendAction
	sessions []sendreview.Session
	preview sendreview.Preview
	answer sendreview.Answer
	commit sendreview.CommitResult
	err error
}

type sendDelta struct{ seal, text string }

type sessionSendPanel struct {
	home *homeRuntime
	homeAt homeGeneration
	source sendreview.Source
	live bool
	lastAction sessionSendAction
	route sendreview.Route
	model sendreview.Model
	sessions []sendreview.Session
	selected sendreview.Session
	prompt, first, last, notice string
	noHistory, started bool
	pending <-chan sessionSendReply
	deltas <-chan sendDelta
	stop context.CancelFunc
}

func (p *sessionSendPanel) start(ctx context.Context, action sessionSendAction, work func(context.Context, chan<- sendDelta) sessionSendReply) {
	access := homeRead
	switch action {
	case sendDispatch:
		access = homeSend
	case sendCommit:
		access = homeWrite
	}
	ctx, lease, ok := beginHomeAction(p.home, p, p.homeAt, ctx, access)
	if !ok {
		p.notice = "The selected provider action is no longer available."
		switch action {
		case sendPreview:
			p.model.LandPreview(sendreview.Preview{}, errBoundSessionSend)
		case sendDispatch:
			p.model.LandAnswer(sendreview.Answer{Phase: sendreview.Failed, Seal: p.model.Plan.Seal}, nil)
		case sendCommit:
			p.model.LandCommit(sendreview.CommitResult{}, errBoundSessionSend)
		}
		return
	}
	ctx, stop := context.WithCancel(ctx)
	out, deltas := make(chan sessionSendReply, 1), make(chan sendDelta, 1)
	p.pending, p.deltas, p.stop, p.lastAction = out, deltas, stop, action
	go func() {
		r := work(ctx, deltas)
		r.action, r.lease = action, lease
		out <- r
	}()
}

func (p *sessionSendPanel) poll() {
	for range 2 {
		select {
		case v := <-p.deltas:
			p.model.LandDelta(v.seal, v.text)
		default:
		}
	}
	select {
	case r := <-p.pending:
		uncertain := (r.action == sendDispatch && r.answer.Phase == sendreview.Uncertain) ||
			(r.action == sendCommit && r.commit.Phase == sendreview.Uncertain)
		land := finishHomeAction(p.home, r.lease, uncertain)
		p.stop()
		p.pending, p.deltas, p.stop = nil, nil, nil
		if !land {
			switch r.action {
			case sendDispatch:
				p.model.CancelSend()
				p.model.LandAnswer(sendreview.Answer{}, context.Canceled)
			case sendPreview:
				p.model.LandPreview(sendreview.Preview{}, context.Canceled)
			default:
				p.notice = "The local read was cancelled."
			}
			return
		}
		switch r.action {
		case sendList:
			if r.err != nil || len(r.sessions) > 8 {
				p.notice = "Could not load the selected session."
			} else {
				p.sessions = append([]sendreview.Session(nil), r.sessions...)
			}
		case sendPreview:
			p.model.LandPreview(r.preview, r.err)
		case sendDispatch:
			p.model.LandAnswer(r.answer, r.err)
		case sendCommit:
			p.model.LandCommit(r.commit, r.err)
		}
	default:
	}
}

func (p *sessionSendPanel) list(ctx context.Context) {
	if p.pending != nil {
		return
	}
	p.notice = ""
	p.started = true
	p.start(ctx, sendList, func(ctx context.Context, _ chan<- sendDelta) sessionSendReply {
		list, err := p.source.List(ctx)
		return sessionSendReply{sessions: list, err: err}
	})
}

func (p *sessionSendPanel) choose(row sendreview.Session) {
	if p.pending == nil && p.model.Phase == sendreview.Draft {
		p.selected, p.prompt, p.first, p.last = row, "", "", ""
		p.noHistory = false
		p.notice = ""
	}
}

func (p *sessionSendPanel) preview(ctx context.Context) {
	if p.pending != nil || p.selected.ID == "" {
		return
	}
	r := sendreview.Request{SessionID: p.selected.ID, ExpectedRevision: p.selected.Revision, UserText: p.prompt,
		NoHistory: p.noHistory, Route: p.route}
	if !p.noHistory {
		first, a := strconv.ParseUint(strings.TrimSpace(p.first), 10, 64)
		last, b := strconv.ParseUint(strings.TrimSpace(p.last), 10, 64)
		if a != nil || b != nil {
			p.notice = "Choose a saved revision range or explicitly select no history."
			return
		}
		r.First, r.Last = first, last
	}
	if !p.model.BeginPreview(r, p.selected, p.route) {
		p.notice = "Choose up to eight saved pairs and enter a bounded prompt."
		return
	}
	p.notice = ""
	p.start(ctx, sendPreview, func(ctx context.Context, _ chan<- sendDelta) sessionSendReply {
		view, err := p.source.Preview(ctx, r)
		return sessionSendReply{preview: view, err: err}
	})
}

func (p *sessionSendPanel) send(ctx context.Context) {
	if p.pending != nil {
		return
	}
	seal, ok := p.model.BeginSend()
	if !ok {
		return
	}
	p.start(ctx, sendDispatch, func(ctx context.Context, deltas chan<- sendDelta) sessionSendReply {
		a, err := p.source.Send(ctx, seal, func(text string) error {
			select {
			case deltas <- sendDelta{seal, text}:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		return sessionSendReply{answer: a, err: err}
	})
}

func (p *sessionSendPanel) cancel() {
	if p.model.CancelSend() && p.stop != nil {
		if p.home != nil {
			_ = p.home.cancel(p.homeAt)
		} else {
			p.stop()
		}
	}
}

func (p *sessionSendPanel) commit(ctx context.Context) {
	if p.pending != nil {
		return
	}
	receipt, ok := p.model.BeginCommit()
	if !ok {
		return
	}
	p.start(ctx, sendCommit, func(ctx context.Context, _ chan<- sendDelta) sessionSendReply {
		r, err := p.source.Commit(ctx, receipt)
		return sessionSendReply{commit: r, err: err}
	})
}

func (p *sessionSendPanel) discard(ctx context.Context) {
	if p.pending != nil {
		return
	}
	if source, ok := p.source.(interface{ Discard() }); ok {
		source.Discard()
	}
	p.model = sendreview.Model{}
	p.choose(sendreview.Session{})
	p.sessions = nil
	p.list(ctx)
}

func sendStatus(m sendreview.Model) string {
	switch m.Phase {
	case sendreview.Previewing:
		return "Checking the exact send preview"
	case sendreview.Ready:
		return "Exact send preview ready"
	case sendreview.Sending:
		return "Streaming fixture reply. Not saved."
	case sendreview.Cancelling:
		return "Cancelling send"
	case sendreview.Complete:
		return "Completed answer. Not saved."
	case sendreview.Committing:
		return "Recording this completed turn"
	case sendreview.Committed:
		return fmt.Sprintf("Saved in this fixture session at revision %d.", m.Commit.Revision)
	case sendreview.Cancelled:
		return "Cancelled. No turn saved."
	case sendreview.Failed:
		return "Review failed. Nothing saved."
	case sendreview.Stale:
		return "Stale session. No turn saved."
	case sendreview.Uncertain:
		return "Outcome uncertain. Check the session; do not retry this request."
	default:
		return ""
	}
}

func (p *sessionSendPanel) status() string {
	if !p.live {
		return sendStatus(p.model)
	}
	switch p.model.Phase {
	case sendreview.Sending:
		return "Streaming provider reply. Not saved."
	case sendreview.Committed:
		return fmt.Sprintf("Saved in this local session at revision %d.", p.model.Commit.Revision)
	case sendreview.Failed:
		return "Provider review failed. No turn saved."
	case sendreview.Uncertain:
		if p.lastAction == sendCommit {
			return "Commit unconfirmed. Inspect the operation ID. Do not retry."
		}
		return "Send outcome uncertain. No local turn saved. Do not retry."
	default:
		return sendStatus(p.model)
	}
}

func (d *desktop) sessionSendView(c *ui.Context) {
	p := d.sessionSend
	if !p.started {
		p.list(d.parent)
	}
	p.poll()
	ui.Column(c).Fill().Padding(20).Gap(8).Children(func() {
		ui.Text(c, "Review a session send").FontSize(24).Bold()
		if p.live {
			ui.Text(c, "Live provider. Confirm sends only the exact reviewed text. No tools or attachments.")
			ui.Text(c, "Trusted endpoint: "+literal(p.route.Endpoint))
			ui.Text(c, fmt.Sprintf("Trusted model: %s (%d output tokens max)", literal(p.route.Model), p.route.MaxCompletionTokens))
		} else {
			ui.Text(c, "Offline fixture. No network, credentials, tools or attachments.")
			ui.Text(c, "Trusted endpoint: "+p.route.Endpoint)
			ui.Text(c, fmt.Sprintf("Trusted model: %s (%d output tokens max)", p.route.Model, p.route.MaxCompletionTokens))
		}
		if p.notice != "" {
			ui.Text(c, p.notice).Bold()
		}
		if status := p.status(); status != "" {
			ui.Text(c, status).Bold()
		}
		if p.model.Phase == sendreview.Draft {
			d.composeSessionSend(c, p)
			return
		}
		ui.Text(c, fmt.Sprintf("Session: %s, reviewed revision %d", p.selected.Title, p.model.Request.ExpectedRevision))
		switch p.model.Phase {
		case sendreview.Ready:
			if !p.live && ui.Button(c.Key("confirm-send"), "Confirm this send").Clicked() {
				p.send(d.parent)
			}
			if ui.Button(c.Key("discard-unsent"), "Discard this unsent draft").Clicked() {
				p.discard(d.parent)
			}
		case sendreview.Sending:
			if ui.Button(c.Key("cancel-send"), "Cancel send").Clicked() {
				p.cancel()
			}
		case sendreview.Complete:
			if ui.Button(c.Key("commit-turn"), "Commit completed turn").Clicked() {
				p.commit(d.parent)
			}
			if ui.Button(c.Key("discard-answer"), "Discard unsaved turn").Clicked() {
				p.discard(d.parent)
			}
		case sendreview.Committed, sendreview.Cancelled, sendreview.Failed, sendreview.Stale, sendreview.Uncertain:
			back := "Return to fixture sessions"
			if p.live {
				back = "Return to local session"
			}
			if ui.Button(c.Key("new-draft"), back).Clicked() {
				p.discard(d.parent)
			}
		}
		if p.live && (p.model.Phase == sendreview.Cancelling || p.model.Phase == sendreview.Cancelled) {
			ui.Text(c, "Cancellation cannot retract a request already sent.")
		}
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Gap(7).Selectable().Children(func() {
				if p.model.StreamingText != "" {
					ui.Text(c, "Unsaved stream: "+literal(p.model.StreamingText))
				}
				if p.model.StreamClipped {
					ui.Text(c, "Streaming preview limit reached. Wait for the complete answer.")
				}
				if p.model.Answer.Text != "" {
					ui.Text(c, "Completed assistant answer: "+literal(p.model.Answer.Text))
					if p.live {
						ui.Text(c, "Local operation ID: "+p.model.Answer.Receipt)
					}

				}
				if p.model.Plan.Seal == "" {
					return
				}
				if p.model.Plan.Request.NoHistory {
					ui.Text(c, "No saved history selected.")
				}
				for _, msg := range p.model.Plan.History {
					ui.Text(c, fmt.Sprintf("Saved revision %d · %s: %s", msg.Revision, msg.Role, literal(msg.Text)))
				}
				ui.Text(c, "New user prompt: "+literal(p.model.Plan.Request.UserText)).Bold()
				if p.live && p.model.Phase == sendreview.Ready && ui.Button(c.Key("confirm-live-send"), "Confirm this send").Clicked() {
					p.send(d.parent)
				}
			})
		})
	})
	if p.pending != nil {
		c.After(pollInterval)
	}
}

func (d *desktop) composeSessionSend(c *ui.Context, p *sessionSendPanel) {
	if p.pending != nil {
		if p.live {
			ui.Text(c, "Loading selected local session")
		} else {
			ui.Text(c, "Loading saved fixture sessions")
		}
		return
	}
	if len(p.sessions) == 0 {
		label := "Reload fixture sessions"
		if p.live {
			label = "Reload local session"
		}
		if ui.Button(c.Key("reload-fixtures"), label).Clicked() {
			p.list(d.parent)
		}
		return
	}
	ui.Row(c).Gap(8).Children(func() {
		for _, row := range p.sessions {
			if ui.Button(c.Key(row.ID), "Choose "+row.Title).Clicked() {
				p.choose(row)
			}
		}
	})
	if p.selected.ID == "" {
		ui.Text(c, "Choose a saved session")
		return
	}
	ui.Text(c, fmt.Sprintf("Selected %s · saved revision %d", p.selected.Title, p.selected.Revision))
	ui.Checkbox(c.Key("history-choice"), &p.noHistory, "Send without saved history")
	if !p.noHistory {
		ui.TextInput(c.Key("first-revision"), &p.first).Label("First saved revision").MaxLength(20)
		ui.TextInput(c.Key("last-revision"), &p.last).Label("Last saved revision").MaxLength(20)
	}
	ui.TextArea(c.Key("new-prompt"), &p.prompt).Height(120).Label("New user prompt").MaxLength(sendreview.MaxTextBytes)
	if ui.Button(c.Key("preview-send"), "Preview exact send").Clicked() {
		p.preview(d.parent)
	}
}
