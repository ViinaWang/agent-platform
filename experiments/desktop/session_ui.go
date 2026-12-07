package main

import (
	"context"
	"fmt"
	"time"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sessionview"
	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/home"
	"github.com/egoist/mygo/ui"
)

const previewStep = 125 * time.Millisecond

type readReply struct {
	lease homeLease
	ticket sessionview.Ticket
	list sessionview.ListPage
	turns sessionview.TurnPage
	err error
}

type sessionPanel struct {
	home *homeRuntime
	homeAt homeGeneration
	source sessionview.Source
	local *localSessionPanel
	model sessionview.Model
	pending <-chan readReply
	stop context.CancelFunc
	started bool
	tick time.Time
	previewToken uint64
}

func (s *sessionPanel) request(parent context.Context, t sessionview.Ticket) {
	parent, lease, ok := beginHomeAction(s.home, s, s.homeAt, parent, homeRead)
	if !ok {
		s.model.Fail(t)
		return
	}
	if s.stop != nil {
		s.stop()
	}
	s.tick = time.Time{}
	ctx, cancel := context.WithCancel(parent)
	ch := make(chan readReply, 1)
	s.pending, s.stop = ch, cancel
	source := s.source
	go func() {
		result := readReply{ticket: t, lease: lease}
		switch t.Kind {
		case sessionview.List:
			result.list, result.err = source.List(ctx, t.Cursor, sessionview.SessionLimit)
		case sessionview.Load:
			result.turns, result.err = source.Read(ctx, t.Session, t.After, sessionview.TurnLimit)
		}
		ch <- result // one result, even if the old generation was discarded
	}()
}

func (s *sessionPanel) load(parent context.Context, id sessionview.ID, after uint64) {
	if s.home != nil {
		if !s.home.owns(s, s.homeAt) || s.home.nav.Snapshot().Active != home.Idle {
			return
		}
		if s.local != nil && s.local.draftOwner != id && s.local.input != "" {
			s.local.status = "Discard the local draft before opening another session."
			return
		}
	}
	if t, ok := s.model.BeginRead(id, after); ok {
		if s.local != nil && s.local.draftOwner != id {
			s.local.draftOwner, s.local.input = id, ""
		}
		s.request(parent, t)
	}
}

func (s *sessionPanel) poll() {
	select {
	case result := <-s.pending:
		s.stop()
		s.pending, s.stop = nil, nil
		if !finishHomeAction(s.home, result.lease, false) {
			s.model.Fail(result.ticket)
			return
		}
		switch {
		case result.err != nil:
			s.model.Fail(result.ticket)
		case result.ticket.Kind == sessionview.List:
			s.model.LandList(result.ticket, result.list)
		case result.ticket.Kind == sessionview.Load:
			s.model.LandRead(result.ticket, result.turns)
			if s.home != nil && s.model.Loaded && s.model.Selected.ID == result.ticket.Session {
				g := result.lease.Generation()
				if s.local != nil && s.local.input == "" {
					_ = s.home.nav.SetDirty(g, false)
				}
				selected, err := s.home.nav.SelectSession(g, home.SessionRef{ID: contracts.SessionID(s.model.Selected.ID),
					Revision: contracts.Revision(s.model.History.Revision)}, false)
				if err == nil {
					s.homeAt = selected.Generation
				}
			}
		}
	default:
	}
}

func (s *sessionPanel) startPreview(now time.Time) {
	if token, ok := s.model.BeginPreview(); ok {
		s.previewToken = token
		s.model.PreviewDelta(token, "Mock preview begins. ")
		s.tick = now.Add(previewStep)
	}
}

func (s *sessionPanel) finishPreview(now time.Time, how sessionview.PreviewState) {
	s.advancePreview(now)
	s.model.EndPreview(s.previewToken, how)
	s.tick = time.Time{}
}

func (s *sessionPanel) advancePreview(now time.Time) {
	if !s.tick.IsZero() && !now.Before(s.tick) {
		s.model.PreviewDelta(s.previewToken, "这段预览没有保存。")
		s.tick = time.Time{}
	}
}

func (d *desktop) sessionView(c *ui.Context) {
	s := d.history
	if s.local != nil {
		s.pollLocal(d.parent)
		if s.local.pending != nil {
			c.After(pollInterval)
		}
		if s.source == nil {
			s.localSetup(c, d.parent)
			return
		}
	}
	if !s.started {
		s.started = true
		s.request(d.parent, s.model.BeginList(""))
	}
	s.poll()
	now := c.Now()
	s.advancePreview(now)
	ui.Column(c).Fill().Padding(20).Gap(8).Children(func() {
		ui.Text(c, "Sessions").FontSize(26).Bold()
		if s.local == nil {
			ui.Text(c, "Mock saved history. No files are opened or changed.")
		} else {
			ui.Text(c, "Private local history. No model or tools are available here.")
			s.localActions(c, d.parent)
			if s.local.pending != nil {
				c.After(pollInterval)
				return
			}
		}
		if s.model.Pending() {
			ui.Text(c, "Loading saved history")
		} else if s.model.LoadFailed {
			ui.Text(c, "Could not read this history. Reload to retry.")
		}
		ui.Row(c).Gap(8).Children(func() {
			if (s.home == nil || s.pending == nil) && ui.Button(c.Key("session-list"), "Refresh sessions").Clicked() {
				s.request(d.parent, s.model.BeginList(""))
			}
			if (s.home == nil || s.pending == nil) && s.model.SessionList.Next != "" && ui.Button(c.Key("session-more"), "Next sessions").Clicked() {
				s.request(d.parent, s.model.BeginList(s.model.SessionList.Next))
			}
		})
		if len(s.model.SessionList.Sessions) == 0 && !s.model.Pending() && !s.model.LoadFailed {
			ui.Text(c, "No saved sessions")
		}
		if len(s.model.SessionList.Sessions) > 0 {
			rows := s.model.SessionList.Sessions
			ui.Scroll(c).Height(80).Children(func() {
				ui.Column(c).Gap(4).Children(func() {
					for _, entry := range rows {
						if ui.Button(c.Key(entry.ID), "Open "+entry.Title).Clicked() {
							s.load(d.parent, entry.ID, 0)
						}
					}
				})
			})
		}
		if s.model.Selected.ID == "" {
			ui.Text(c, "Select a saved session")
			return
		}
		ui.Text(c, s.model.Selected.Title).Bold()
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c.Key("session-reopen"), "Reopen saved turns").Clicked() {
				s.load(d.parent, s.model.Selected.ID, 0)
			}
			if s.model.History.Next != 0 && ui.Button(c.Key("session-next-turns"), "Next saved turns").Clicked() {
				s.load(d.parent, s.model.Selected.ID, s.model.History.Next)
			}
		})
		if s.model.Loaded {
			ui.Text(c, fmt.Sprintf("Saved turns through revision %d", s.model.History.Revision))
			if s.local == nil {
				switch s.model.Preview.State {
				case sessionview.Live:
					ui.Row(c).Gap(8).Children(func() {
						if ui.Button(c.Key("interrupt-preview"), "Interrupt preview").Clicked() {
							s.finishPreview(now, sessionview.Interrupted)
						}
						if ui.Button(c.Key("finish-preview"), "Finish mock preview").Clicked() {
							s.finishPreview(now, sessionview.Finished)
						}
					})
				default:
					if ui.Button(c.Key("start-preview"), "Start mock preview").Clicked() {
						s.startPreview(now)
					}
				}
			}
			ui.Scroll(c.Key(s.model.Selected.ID)).Grow(1).Children(func() {
				ui.Column(c).Gap(6).Selectable().Children(func() {
					s.renderPreview(c)
					for _, turn := range s.model.History.Turns {
						ui.Text(c, fmt.Sprintf("Turn %d · Saved", turn.Revision)).Bold()
						ui.Text(c, "You: "+turn.UserText)
						ui.Text(c, "Assistant: "+turn.AssistantText)
						if turn.Read.State != "" {
							ui.Text(c, "Read result · "+readLabel(turn.Read)).Bold()
						}
						if turn.ReviewReceiptRef != "" {
							ui.Text(c, "Recorded review reference (status only): "+turn.ReviewReceiptRef)
						}
					}
				})
			})
		}
	})
	if s.pending != nil {
		c.After(pollInterval)
	}
	if !s.tick.IsZero() {
		c.After(s.tick.Sub(now))
	}
}

func (s *sessionPanel) renderPreview(c *ui.Context) {
	p := &s.model.Preview
	switch p.State {
	case sessionview.Live:
		ui.Text(c, "Streaming preview · Not saved").Bold()
	case sessionview.Interrupted:
		ui.Text(c, "Interrupted preview · Not saved").Bold()
	case sessionview.Finished:
		ui.Text(c, "Finished preview · Not saved").Bold()
	default:
		return
	}
	if p.Clipped() {
		ui.Text(c, "Preview shows the latest 512 characters.")
	}
	ui.Text(c, p.Text())
}

func readLabel(read sessionview.ReadResult) string {
	switch read.State {
	case "completed":
		return fmt.Sprintf("Read only: %s (%d bytes)", read.Name, read.Bytes)
	case "refused":
		return "Read refused"
	default:
		return "Read result unavailable"
	}
}
