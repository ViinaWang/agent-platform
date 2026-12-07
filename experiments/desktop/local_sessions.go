package main

import (
	"context"
	"errors"
	"strings"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sessionview"
	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionclient"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionstore"
	"github.com/egoist/mygo/ui"
)

type storedSource struct{ client sessionclient.Client }

var _ sessionview.Source = (*storedSource)(nil)

func (s *storedSource) List(ctx context.Context, cursor string, limit int) (sessionview.ListPage, error) {
	p, err := s.client.List(ctx, contracts.SessionID(cursor), limit)
	if err != nil {
		return sessionview.ListPage{}, err
	}
	out := sessionview.ListPage{Next: string(p.Next), Sessions: make([]sessionview.Summary, 0, len(p.Sessions))}
	for _, row := range p.Sessions {
		out.Sessions = append(out.Sessions, sessionview.Summary{
			ID: sessionview.ID(row.ID), Revision: uint64(row.Revision), Title: "Local " + string(row.ID),
		})
	}
	return out, nil
}

func (s *storedSource) Read(ctx context.Context, id sessionview.ID, after uint64, limit int) (sessionview.TurnPage, error) {
	p, err := s.client.Read(ctx, contracts.SessionID(id), contracts.Revision(after), limit)
	if err != nil {
		return sessionview.TurnPage{}, err
	}
	out := sessionview.TurnPage{SessionID: id, Revision: uint64(p.Session.Revision), Next: uint64(p.Next),
		Turns: make([]sessionview.Turn, 0, len(p.Turns))}
	last := after
	for _, row := range p.Turns {
		if row.SessionID != contracts.SessionID(id) || uint64(row.Revision) != last+1 {
			return sessionview.TurnPage{}, sessionclient.ErrProjection
		}
		last = uint64(row.Revision)
		out.Turns = append(out.Turns, sessionview.Turn{SessionID: id, Revision: last,
			OperationID: string(row.OperationID), UserText: row.UserText, AssistantText: row.AssistantText,
			ReviewReceiptRef: row.ReviewReceiptRef})
	}
	return out, nil
}

type localSessionResult struct {
	lease homeLease
	action string
	source *storedSource
	id     sessionview.ID
	op     contracts.OperationID
	err    error
}

type localSessionPanel struct {
	dir, input, status string
	source     *storedSource
	draftOwner sessionview.ID
	pending    <-chan localSessionResult
	unconfirmed bool
}

func (s *sessionPanel) attemptLocal(ctx context.Context, access homeAccess, run func(context.Context) localSessionResult) {
	if s.local.pending != nil || ctx.Err() != nil {
		return
	}
	ctx, lease, ok := beginHomeAction(s.home, s, s.homeAt, ctx, access)
	if !ok {
		return
	}
	ch := make(chan localSessionResult, 1)
	s.local.pending = ch
	go func() {
		r := run(ctx)
		r.lease = lease
		ch <- r
	}()
}

func (s *sessionPanel) connectLocal(ctx context.Context, initialize bool) {
	if s.local.pending != nil {
		return
	}
	state := s.local.dir
	access := homeRead
	intent := OpenExisting
	if initialize {
		access, intent = homeWrite, InitializeEmpty
	}
	if s.home != nil {
		if !s.home.owns(s, s.homeAt) || s.local.source != nil || s.local.input != "" {
			return
		}
		verified, err := ValidateSession(SessionSetup{StateDir: state, Intent: intent})
		if err != nil {
			s.local.status = "Select an absolute private local session directory."
			return
		}
		state = verified.StateDir
		// Clicking Open/Initialize submits the validated setup form rather
		// than discarding it. An already open session cannot be replaced here.
		reset, err := s.home.nav.ResetScope(s.homeAt, true)
		if err != nil {
			return
		}
		s.homeAt = reset.Generation
	}
	s.attemptLocal(ctx, access, func(ctx context.Context) localSessionResult {
		client, err := sessionclient.Select(state)
		if err == nil && initialize {
			err = client.Initialize(ctx)
		}
		if err == nil {
			_, err = client.List(ctx, "", 1)
		}
		return localSessionResult{action: "connect", source: &storedSource{client}, err: err}
	})
}

func (s *sessionPanel) createLocal(ctx context.Context) {
	source := s.local.source
	if source == nil || s.model.Pending() || s.local.unconfirmed {
		return
	}
	s.attemptLocal(ctx, homeWrite, func(ctx context.Context) localSessionResult {
		created, err := source.client.Create(ctx)
		return localSessionResult{action: "create", id: sessionview.ID(created.ID), err: err}
	})
}

func (s *sessionPanel) commitLocalMock(ctx context.Context) {
	source := s.local.source
	if source == nil || s.local.unconfirmed || s.model.Pending() || !s.model.Loaded ||
		s.local.draftOwner != s.model.Selected.ID || strings.TrimSpace(s.local.input) == "" {
		return
	}
	id, user := s.model.Selected.ID, s.local.input
	expected := contracts.Revision(s.model.History.Revision)
	op := sessionclient.NewOperationID()
	s.attemptLocal(ctx, homeWrite, func(ctx context.Context) localSessionResult {
		_, err := source.client.CommitMock(ctx, contracts.SessionID(id), expected, op, user, true)
		return localSessionResult{action: "commit", id: id, op: op, err: err}
	})
}

func (s *sessionPanel) pollLocal(ctx context.Context) {
	l := s.local
	select {
	case r := <-l.pending:
		l.pending = nil
		if !finishHomeAction(s.home, r.lease, errors.Is(r.err, sessionstore.ErrCommitUnknown)) {
			l.status = "Local action cancelled."
			return
		}
		if r.err != nil {
			switch {
			case errors.Is(r.err, sessionstore.ErrCommitUnknown):
				l.unconfirmed = true
				l.status = "Commit unconfirmed. Inspect saved state before trying again."
				if r.op != "" {
					l.status += " Operation: " + string(r.op)
				}
			case r.action == "connect":
				l.status = "Local sessions unavailable. Inspect state or deliberately select a fresh private directory."
			case errors.Is(r.err, sessionstore.ErrConflict):
				l.status = "Session changed. Reopen saved turns before committing."
			default:
				l.status = "Local session action unavailable."
			}
			return
		}
		switch r.action {
		case "connect":
			if s.home != nil {
				bound, err := s.home.nav.BindSessions(r.lease.Generation())
				if err != nil {
					l.status = "The local session scope is no longer current."
					return
				}
				s.homeAt = bound.Generation
			}
			l.source, s.source = r.source, r.source
			l.status = "Private local sessions opened."
		case "create":
			l.status = "Created a local session."
			s.request(ctx, s.model.BeginList(""))
		case "commit":
			l.input = ""
			l.status = "Mock turn committed locally."
			s.load(ctx, r.id, 0)
		}
	default:
	}
}

func (s *sessionPanel) localSetup(c *ui.Context, ctx context.Context) {
	l := s.local
	ui.Column(c).Fill().Padding(20).Gap(8).Children(func() {
		ui.Text(c, "Local sessions").FontSize(26).Bold()
		ui.Text(c, "Explicit private local state only. No model, tools or automatic continuation.")
		if l.status != "" {
			ui.Text(c, l.status)
		}
		if l.pending != nil {
			ui.Text(c, "Checking local session state")
			return
		}
		ui.TextInput(c, &l.dir).Label("Private local session directory").MaxLength(4096)
		if ui.Button(c.Key("local-sessions-open"), "Open local sessions").Clicked() {
			s.connectLocal(ctx, false)
		}
		if ui.Button(c.Key("local-sessions-init"), "Initialize empty private directory").Clicked() {
			s.connectLocal(ctx, true)
		}
	})
}

func (s *sessionPanel) localActions(c *ui.Context, ctx context.Context) {
	l := s.local
	if l.status != "" {
		ui.Text(c, l.status).Bold()
	}
	if l.pending != nil {
		ui.Text(c, "Recording local session action")
		return
	}
	if l.unconfirmed || s.model.Pending() {
		return
	}
	if ui.Button(c.Key("local-session-create"), "Create local session").Clicked() {
		s.createLocal(ctx)
	}
	if s.model.Loaded {
		ui.TextArea(c, &l.input).Label("Local message for mock turn").MaxLength(4096)
		if s.home != nil && l.input != "" && ui.Button(c.Key("local-session-discard"), "Discard local draft").Clicked() {
			l.input = ""
			_ = s.home.nav.SetDirty(s.homeAt, false)
		}
		if ui.Button(c.Key("local-session-commit"), "Commit mock turn").Clicked() {
			s.commitLocalMock(ctx)
		}
	}
}
