package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/workbench"
	"github.com/ViinaWang/agent-platform/internal/pa/filereview"
	"github.com/ViinaWang/agent-platform/internal/pa/filework"
	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
	"github.com/egoist/mygo/ui"
)

// The source can match a copied view to its in-memory evidence capability.
// Only Attach sees the excerpt, for equality checking inside this process.
// Mutating methods never receive or record the excerpt.
type workbenchReviewSource interface {
	Attach(context.Context, workbench.Scope, workbench.Evidence) (workbenchReviewLink, error)
}

type workbenchReviewLink interface {
	Preview(context.Context, workbenchReviewTarget, string, string) (filereview.Reply, error)
	Decide(context.Context, workbenchReviewTarget, string, filereview.Reference, string, bool) (filereview.Reply, error)
	Apply(context.Context, workbenchReviewTarget, string, filereview.Reference, string) (filereview.Reply, error)
}

type workbenchReviewTarget struct {
	State, Path, Backend string
	Initialize bool
}

var (
	errWBREvidenceStale = errors.New("selected evidence changed")
	errWBREvidenceUnavailable = errors.New("selected evidence could not be verified")
)

const (
	wbrAttached = "Evidence attached to this local review"
	wbrPreviewReady = "Exact workbench review ready"
	wbrApproved = "Approved. Target unchanged."
	wbrRejected = "Rejected. Target unchanged."
	wbrApplied = "Applied the separately approved draft."
	wbrFakeApplied = "Simulated Apply completed. No files changed."
	wbrEvidenceStale = "Evidence changed. Review denied."
	wbrEvidenceUnavailable = "Evidence cannot be verified. Review denied."
	wbrTargetStale = "Target or review binding changed. Review denied."
	wbrUncertain = "Outcome uncertain. Do not retry."
)

type workbenchReviewAction string

const (
	wbrAttach workbenchReviewAction = "attach"
	wbrPreview workbenchReviewAction = "preview"
	wbrApprove workbenchReviewAction = "approve"
	wbrReject workbenchReviewAction = "reject"
	wbrApply workbenchReviewAction = "apply"
)

type workbenchReviewRequest struct {
	target workbenchReviewTarget
	userRunID string
	draft string
}

type workbenchReviewReply struct {
	lease homeLease
	link workbenchReviewLink
	reply filereview.Reply
	err error
}

type workbenchReviewPanel struct {
	home *homeRuntime
	homeAt homeGeneration
	source workbenchReviewSource
	scope workbench.Scope
	evidence workbench.Evidence
	fixture bool
	state, target, draft string
	sqlite, initialize bool

	link workbenchReviewLink
	pending <-chan workbenchReviewReply
	stop context.CancelFunc
	action workbenchReviewAction
	status string
	frozen workbenchReviewRequest
	ref filereview.Reference
	before, after string
	allowApply, showing, terminal bool
}

func (p *workbenchReviewPanel) start(parent context.Context, action workbenchReviewAction, do func(context.Context) workbenchReviewReply) {
	access := homeRead
	if action != wbrAttach {
		access = homeWrite
	}
	parent, lease, ok := beginHomeAction(p.home, p, p.homeAt, parent, access)
	if !ok {
		return
	}
	ctx, stop := context.WithCancel(parent)
	out := make(chan workbenchReviewReply, 1)
	p.pending, p.stop, p.action = out, stop, action
	go func() {
		r := do(ctx)
		r.lease = lease
		out <- r
	}()
}

func (p *workbenchReviewPanel) attach(ctx context.Context) {
	if p.pending != nil || p.link != nil || p.terminal || p.scope.ID == "" || p.evidence.ScopeID != p.scope.ID {
		return
	}
	source, scope, evidence := p.source, p.scope, p.evidence
	p.start(ctx, wbrAttach, func(ctx context.Context) workbenchReviewReply {
		link, err := source.Attach(ctx, scope, evidence)
		return workbenchReviewReply{link: link, err: err}
	})
}

func (p *workbenchReviewPanel) preview(ctx context.Context) {
	if p.pending != nil || p.link == nil || p.showing || p.terminal {
		return
	}
	if !filepath.IsAbs(p.state) || p.target == "." || !fs.ValidPath(p.target) || len(p.target) > 1024 ||
		strings.ContainsAny(p.target, "\\:\r\n\x00") || p.draft == "" || len(p.draft) > maxReviewBytes || !policy.Text(p.draft) {
		p.status = "Choose an absolute private state path, relative file, and bounded draft."
		return
	}
	backend := "files"
	if p.sqlite {
		backend = "sqlite"
	}
	r := workbenchReviewRequest{
		target: workbenchReviewTarget{State: p.state, Path: p.target, Backend: backend, Initialize: p.initialize},
		userRunID: "desktop-workbench-" + rand.Text(),
		draft: p.draft,
	}
	p.frozen = r
	link := p.link
	p.start(ctx, wbrPreview, func(ctx context.Context) workbenchReviewReply {
		reply, err := link.Preview(ctx, r.target, r.userRunID, r.draft)
		return workbenchReviewReply{reply: reply, err: err}
	})
}

func (p *workbenchReviewPanel) change(ctx context.Context, action workbenchReviewAction) {
	if p.pending != nil || p.link == nil || !p.showing || p.terminal {
		return
	}
	switch action {
	case wbrApprove, wbrReject:
		if p.status != wbrPreviewReady {
			return
		}
	case wbrApply:
		if !p.allowApply || p.status != wbrApproved {
			return
		}
	default:
		return
	}
	p.allowApply = false
	r, ref, link := p.frozen, p.ref, p.link
	r.target.Initialize = false
	p.start(ctx, action, func(ctx context.Context) workbenchReviewReply {
		if action == wbrApply {
			reply, err := link.Apply(ctx, r.target, r.userRunID, ref, r.draft)
			return workbenchReviewReply{reply: reply, err: err}
		}
		reply, err := link.Decide(ctx, r.target, r.userRunID, ref, r.draft, action == wbrApprove)
		return workbenchReviewReply{reply: reply, err: err}
	})
}

func (p *workbenchReviewPanel) poll() {
	select {
	case v := <-p.pending:
		land := finishHomeAction(p.home, v.lease, v.reply.State == journal.Uncertain ||
			errors.Is(v.err, filework.ErrUncertain) || isAmbiguousApply(p.action == wbrApply, v.err))
		p.stop()
		p.pending, p.stop = nil, nil
		if !land {
			p.deny("Review action cancelled. No further action is available.")
			return
		}
		p.resolve(v)
	default:
	}
}

func (p *workbenchReviewPanel) deny(status string) {
	p.status, p.terminal, p.allowApply = status, true, false
}

func (p *workbenchReviewPanel) resolve(v workbenchReviewReply) {
	r := v.reply
	switch {
	case r.State == journal.Uncertain || errors.Is(v.err, filework.ErrUncertain):
		p.deny(wbrUncertain)
	case errors.Is(v.err, errWBREvidenceStale):
		p.deny(wbrEvidenceStale)
	case errors.Is(v.err, errWBREvidenceUnavailable):
		p.deny(wbrEvidenceUnavailable)
	case errors.Is(v.err, filework.ErrStale) || errors.Is(v.err, filereview.ErrRefMismatch) || r.State == journal.Stale:
		p.deny(wbrTargetStale)
	case p.action == wbrApply && v.err != nil:
		p.deny(wbrUncertain)
	case v.err != nil:
		p.deny("Review refused. Open a new review before changing anything.")
	case p.action == wbrAttach && v.link != nil:
		p.link, p.status = v.link, wbrAttached
	case p.action == wbrPreview && r.State == journal.Pending:
		if !p.acceptPreview(r) {
			p.deny("Exact preview did not match. No approval is available.")
		}
	case p.action == wbrApprove && r.State == journal.Approved && p.sameReply(r):
		p.status, p.allowApply = wbrApproved, true
	case p.action == wbrReject && r.State == journal.Rejected && p.sameReply(r):
		p.deny(wbrRejected)
	case p.action == wbrApply && r.State == journal.Applied && p.sameReply(r):
		if p.fixture {
			p.deny(wbrFakeApplied)
		} else {
			p.deny(wbrApplied)
		}
	case p.action == wbrApply:
		p.deny(wbrUncertain)
	default:
		p.deny("Unexpected review response. No further action is available.")
	}
}

func (p *workbenchReviewPanel) acceptPreview(r filereview.Reply) bool {
	if r.Reference == nil || r.Before == nil || r.After == nil {
		return false
	}
	ref, before, after := *r.Reference, *r.Before, *r.After
	if ref.RunID != r.RunID || ref.Path != p.frozen.target.Path || after != p.frozen.draft ||
		len(before) > maxReviewBytes || !policy.Text(before) ||
		ref.Version != policy.Digest(before) || ref.ReplacementVersion != policy.Digest(after) {
		return false
	}
	if _, err := filereview.Encode(ref); err != nil {
		return false
	}
	p.ref, p.before, p.after = ref, before, after
	p.status, p.showing = wbrPreviewReady, true
	return true
}

func (p *workbenchReviewPanel) sameReply(r filereview.Reply) bool {
	return p.showing && r.RunID == p.ref.RunID && (r.Reference == nil || *r.Reference == p.ref)
}

func (d *desktop) workbenchReviewView(c *ui.Context, p *workbenchReviewPanel) {
	p.poll()
	ui.Column(c).Fill().Padding(20).Gap(8).Children(func() {
		ui.Text(c, "Review change with selected evidence").FontSize(24).Bold()
		if p.fixture {
			ui.Text(c, "Simulation only. No file can change here.")
		}
		ui.Text(c, fmt.Sprintf("Evidence: %s, lines %d-%d", p.evidence.Path, p.evidence.StartLine, p.evidence.EndLine))
		ui.Text(c, "Evidence stays in this window. It is not sent or saved.")
		if p.status != "" {
			ui.Text(c, p.status).Bold()
		}
		if p.home != nil && p.status == wbrUncertain && p.ref.RunID != "" {
			ui.Text(c, "Recorded run ID: "+literal(p.ref.RunID))
		}
		switch {
		case p.pending != nil:
			ui.Text(c, "Waiting for review result")
			if p.home == nil && p.action != wbrApply && ui.Button(c, "Cancel review request").Clicked() {
				p.stop()
			}
		case p.terminal:
		case p.link == nil:
			if ui.Button(c, "Attach selected evidence").Clicked() {
				p.attach(d.parent)
			}
		case !p.showing:
			ui.TextInput(c, &p.state).Label("Absolute review state").MaxLength(4096)
			ui.TextInput(c, &p.target).Label("Relative review target").MaxLength(1024)
			ui.Checkbox(c, &p.sqlite, "SQLite review state")
			ui.Checkbox(c, &p.initialize, "Initialize empty external review state")
			ui.TextArea(c, &p.draft).Label("Exact human draft").Height(100).MaxLength(maxReviewBytes)
			if ui.Button(c, "Preview exact workbench change").Clicked() {
				p.preview(d.parent)
			}
		default:
			ui.Row(c).Gap(8).Children(func() {
				if p.status == wbrPreviewReady {
					if ui.Button(c, "Approve workbench draft").Clicked() {
						p.change(d.parent, wbrApprove)
					}
					if ui.Button(c, "Reject workbench draft").Clicked() {
						p.change(d.parent, wbrReject)
					}
				}
				if p.allowApply && ui.Button(c, "Apply exact workbench draft").Clicked() {
					p.change(d.parent, wbrApply)
				}
			})
		}
		if p.home == nil && p.pending == nil && ui.Button(c, "Back to workbench").Clicked() {
			if p.status == wbrApplied && p.frozen.target.Path == p.evidence.Path {
				d.workbench.model.ClearEvidence()
			}
			d.workbench.review = nil
			c.Invalidate()
		}
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Gap(6).Selectable().Children(func() {
				ui.Text(c, "Selected excerpt: "+literal(p.evidence.Excerpt))
				if p.showing {
					ui.Text(c, "Target: "+literal(p.frozen.target.Path))
					ui.Text(c, "Before: "+literal(p.before))
					ui.Text(c, "After: "+literal(p.after))
				}
			})
		})
	})
	if p.pending != nil {
		c.After(pollInterval)
	}
}
