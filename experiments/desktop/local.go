package main

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"

	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/workspace"
	host "github.com/ViinaWang/agent-platform/internal/pa/workspacedemo"
	"github.com/egoist/mygo/ui"
)

const maxReviewBytes = 4096

const (
	localPreview = "Preview ready"
	localApproved = "Approved. README unchanged."
	localApplied = "Applied to README"
	localRejected = "Rejected. README unchanged."
	localStale = "Stale review. Start a fresh preview."
	localUncertain = "Outcome uncertain. Inspect manually. No retry."
	localRefused = "Review unavailable. Check the initialized folder pair and state backend."
	localTooLarge = "README is too large for a full desktop preview. No approval available."
)

type localResult struct {
	selection host.Selection
	reply host.Reply
	err error
}

type localReview struct {
	dir, stateDir, lookupID string
	sqlite bool
	selection host.Selection
	reply host.Reply
	pending <-chan localResult
	action host.Action
	status string
	preview bool
	mayApply bool
}

func (l *localReview) open(ctx context.Context, readStatus bool) {
	if l.pending != nil || l.reply.RunID != "" {
		return
	}
	loc := host.Location{Dir: l.dir, StateDir: l.stateDir, Backend: "files"}
	if l.sqlite {
		loc.Backend = "sqlite"
	}
	r := host.Request{Action: host.Preview, RunID: "desktop-" + rand.Text()}
	if readStatus {
		r.Action, r.RunID = host.Status, strings.TrimSpace(l.lookupID)
		if r.RunID == "" {
			return
		}
	}
	l.begin(r.Action, func() localResult {
		s, err := host.Select(ctx, loc)
		if err != nil {
			return localResult{err: err}
		}
		reply, err := s.Execute(ctx, r)
		return localResult{s, reply, err}
	})
}

func (l *localReview) begin(action host.Action, do func() localResult) {
	out := make(chan localResult, 1)
	l.pending, l.action = out, action
	go func() { out <- do() }()
}

func (l *localReview) change(ctx context.Context, action host.Action) {
	if l.pending != nil {
		return
	}
	switch action {
	case host.Approve, host.Reject:
		if l.status != localPreview || !l.preview {
			return
		}
	case host.Apply:
		if l.status != localApproved || !l.mayApply {
			return
		}
	default:
		return
	}
	// Consume the local UI capability before dispatch, even if the host
	// refuses. No update can enable a retry after an apply attempt.
	l.mayApply = false
	s, r := l.selection, host.Request{Action: action, RunID: l.reply.RunID, Version: l.reply.Version}
	l.begin(action, func() localResult {
		reply, err := s.Execute(ctx, r)
		return localResult{s, reply, err}
	})
}

func (l *localReview) pump() {
	select {
	case v := <-l.pending:
		l.pending = nil
		l.selection = v.selection
		if v.reply.RunID != "" {
			// Retain the exact reviewed snapshot for display. Mutation replies
			// may return a live version; do not replace our approved version.
			if l.reply.RunID == "" {
				l.reply = v.reply
			}
		}
		l.resolve(v)
	default:
	}
}

func (l *localReview) resolve(v localResult) {
	state := journal.State(v.reply.State)
	switch {
	case state == journal.Uncertain || (l.action == host.Apply && v.err != nil && state == ""):
		l.status = localUncertain
	case state == journal.Stale || errors.Is(v.err, host.ErrReviewVersion) || errors.Is(v.err, workspace.ErrStale):
		l.status = localStale
	case v.err != nil:
		l.status = localRefused
	case state == journal.Applied:
		l.status = localApplied
	case state == journal.Rejected:
		l.status = localRejected
	case state == journal.Approved:
		l.mayApply = l.action == host.Approve && l.preview
		if l.mayApply {
			l.status = localApproved
		} else {
			l.status = "Recorded approval. Status only."
		}
	case state == journal.Pending && l.action == host.Preview:
		l.preview = v.reply.Before != nil && v.reply.After != nil &&
			len(*v.reply.Before) <= maxReviewBytes && len(*v.reply.After) <= maxReviewBytes
		if l.preview {
			l.status = localPreview
		} else {
			l.status = localTooLarge
			l.reply.Before, l.reply.After = nil, nil
		}
	case state == journal.Pending && l.action == host.Status:
		l.status = "No decision recorded. Status only."
	default:
		l.status = localRefused
	}
}

func (d *desktop) localView(c *ui.Context) {
	l := d.local
	l.pump()
	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		ui.Text(c, "Local workspace review").FontSize(26).Bold()
		ui.Text(c, "Use an existing demo workspace and its private state folder.")
		if l.status != "" {
			ui.Text(c, l.status).Bold()
		}
		if l.pending != nil {
			ui.Text(c, "Checking local review")
		} else if l.reply.RunID == "" {
			ui.TextInput(c, &l.dir).Label("Workspace path").Placeholder("Workspace path").MaxLength(4096)
			ui.TextInput(c, &l.stateDir).Label("State path").Placeholder("State path").MaxLength(4096)
			ui.Checkbox(c, &l.sqlite, "SQLite state")
			if ui.Button(c, "Preview README").Clicked() {
				l.open(d.parent, false)
			}
			ui.TextInput(c, &l.lookupID).Label("Existing run ID").Placeholder("Existing run ID").MaxLength(256)
			if ui.Button(c, "Check recorded status").Clicked() {
				l.open(d.parent, true)
			}
		} else {
			switch l.status {
			case localPreview:
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c.Key("approve"), "Approve review").Clicked() {
						l.change(d.parent, host.Approve)
					}
					if ui.Button(c.Key("reject"), "Reject review").Clicked() {
						l.change(d.parent, host.Reject)
					}
				})
			case localApproved:
				if l.mayApply && ui.Button(c.Key("apply"), "Apply to README").Clicked() {
					l.change(d.parent, host.Apply)
				}
			}
			if ui.Button(c, "Clear selection").Clicked() {
				d.local = &localReview{}
				c.Invalidate()
			}
		}
		if l.pending == nil && ui.Button(c, "Back to simulation").Clicked() {
			d.local = nil
			c.Invalidate()
		}
		if l.reply.RunID != "" {
			loc := l.selection.Location()
			ui.Scroll(c).Grow(1).Children(func() {
				ui.Column(c).Gap(6).Selectable().Children(func() {
					ui.Text(c, "Run ID: "+literal(l.reply.RunID))
					ui.Text(c, "Workspace: "+literal(loc.Dir))
					ui.Text(c, "State: "+literal(loc.StateDir)+" ("+loc.Backend+")")
					if l.preview {
						ui.Text(c, "Review: README.md")
						ui.Text(c, "Before: "+literal(*l.reply.Before))
						ui.Text(c, "After: "+literal(*l.reply.After))
					}
				})
			})
		}
	})
	if l.pending != nil {
		c.After(pollInterval)
	}
}
