package main

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"

	"github.com/ViinaWang/agent-platform/internal/pa/filereview"
	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/filework"
	"github.com/egoist/mygo/ui"
)

const filePreviewReady = "Selected file preview ready"
const fileApproved = "Approved. The file is unchanged."
const fileApplied = "Applied the reviewed replacement."
const fileRejected = "Rejected. The file is unchanged."
const fileUncertain = "Outcome uncertain. Reopen recorded status before any new action."

type fileResult struct {
	lease homeLease
	selection filereview.Selection
	reply filereview.Reply
	err error
}

type filePanel struct {
	home *homeRuntime
	homeAt homeGeneration
	statusOnly bool
	root, state, path, draft, lookup string
	sqlite, create bool

	selection filereview.Selection
	snapshot filereview.Reply
	pending <-chan fileResult
	stop context.CancelFunc
	action filereview.Action
	status string
	showing, mayApply bool
}

// Only the host executor crosses the filesystem boundary. The panel takes a
// value copy of the selected scope and reviewed text before dispatch.
func (f *filePanel) begin(ctx context.Context, s filereview.Selection, r filereview.Request) {
	if f.pending != nil || (f.statusOnly && (r.Action != filereview.Status || s.Create)) {
		return
	}
	access := homeRead
	if r.Action != filereview.Status {
		access = homeWrite
	}
	ctx, lease, ok := beginHomeAction(f.home, f, f.homeAt, ctx, access)
	if !ok {
		return
	}
	child, stop := context.WithCancel(ctx)
	out := make(chan fileResult, 1)
	f.pending, f.stop, f.action = out, stop, r.Action
	f.status = "Checking selected file review"
	go func() {
		reply, err := filereview.Execute(child, s, r)
		s.Create = false
		out <- fileResult{selection: s, reply: reply, err: err, lease: lease}
	}()
}

func (f *filePanel) open(ctx context.Context, statusOnly bool) {
	if f.pending != nil || f.snapshot.RunID != "" || (f.statusOnly && !statusOnly) {
		return
	}
	backend := "files"
	if f.sqlite {
		backend = "sqlite"
	}
	s := filereview.Selection{Root: f.root, State: f.state, Target: f.path, Backend: backend, Create: f.create && !statusOnly}
	if statusOnly {
		id := strings.TrimSpace(f.lookup)
		if id != "" {
			f.begin(ctx, s, filereview.Request{Action: filereview.Status, RunID: id})
		}
		return
	}
	original := f.draft
	if len(original) > maxReviewBytes {
		f.status = "Draft exceeds the complete desktop preview limit."
		return
	}
	f.begin(ctx, s, filereview.Request{Action: filereview.Preview, RunID: "selected-" + rand.Text(), Draft: &original})
}

func (f *filePanel) decide(ctx context.Context, a filereview.Action) {
	if f.pending != nil || !f.showing || f.snapshot.Reference == nil || f.snapshot.After == nil {
		return
	}
	switch a {
	case filereview.Approve, filereview.Reject:
		if f.status != filePreviewReady {
			return
		}
	case filereview.Apply:
		if f.status != fileApproved || !f.mayApply {
			return
		}
	default:
		return
	}
	f.mayApply = false
	receipt, replacement := *f.snapshot.Reference, *f.snapshot.After
	f.begin(ctx, f.selection, filereview.Request{Action: a, Reference: &receipt, Draft: &replacement})
}

func (f *filePanel) pump() {
	select {
	case result := <-f.pending:
		land := finishHomeAction(f.home, result.lease, result.reply.State == journal.Uncertain ||
			errors.Is(result.err, filework.ErrUncertain) || isAmbiguousApply(f.action == filereview.Apply, result.err))
		f.stop()
		f.pending, f.stop = nil, nil
		if !land {
			f.status = "Recorded status check cancelled."
			return
		}
		f.resolve(result)
	default:
	}
}

func (f *filePanel) resolve(result fileResult) {
	reply, err := result.reply, result.err
	if f.snapshot.RunID == "" && reply.RunID != "" {
		f.selection, f.snapshot = result.selection, reply
	}
	switch {
	case reply.State == journal.Uncertain || errors.Is(err, filework.ErrUncertain) ||
		(f.action == filereview.Apply && err != nil && reply.State == ""):
		f.status = fileUncertain
	case reply.State == journal.Stale || errors.Is(err, filework.ErrStale) || errors.Is(err, filereview.ErrRefMismatch):
		f.status = "Review is stale or no longer matches. Preview again."
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		f.status = "Review cancelled. Check recorded status if needed."
	case err != nil:
		f.status = "Review unavailable. Check the selected file and private state."
	case f.action == filereview.Status:
		f.status = "Recorded state: " + string(reply.State) + ". Status only."
	case reply.State == journal.Approved:
		f.mayApply = f.action == filereview.Approve && f.showing
		if f.mayApply {
			f.status = fileApproved
		} else {
			f.status = "Recorded approval. Status only."
		}
	case reply.State == journal.Rejected:
		f.status = fileRejected
	case reply.State == journal.Applied:
		f.status = fileApplied
	case f.action == filereview.Preview && reply.State == journal.Pending:
		f.showing = reply.Reference != nil && reply.Before != nil && reply.After != nil &&
			len(*reply.Before) <= maxReviewBytes && len(*reply.After) <= maxReviewBytes
		if f.showing {
			f.status = filePreviewReady
		} else {
			f.snapshot.Before, f.snapshot.After = nil, nil
			f.status = "Complete review is too large for this view. No approval is available."
		}
	default:
		f.status = "No usable preview. Check recorded status."
	}
}

func (d *desktop) selectedView(c *ui.Context) {
	f := d.selected
	f.pump()
	ui.Column(c).Fill().Padding(20).Gap(8).Children(func() {
		if f.statusOnly {
			ui.Text(c, "Check recorded review status").FontSize(26).Bold()
			ui.Text(c, "Choose the exact existing local review. No decision or Apply is available here.")
		} else {
			ui.Text(c, "Review one selected file").FontSize(26).Bold()
			ui.Text(c, "Local host-supplied text only. No file changes until a separate Apply.")
		}
		if f.status != "" {
			ui.Text(c, f.status).Bold()
		}
		switch {
		case f.pending != nil:
			if f.home == nil && ui.Button(c.Key("selected-cancel"), "Cancel or stop waiting").Clicked() && f.stop != nil {
				f.stop()
			}
		case f.snapshot.RunID == "":
			ui.Scroll(c).Grow(1).Children(func() {
				ui.Column(c).Gap(8).Children(func() {
					ui.TextInput(c, &f.root).Label("Absolute workspace").MaxLength(4096)
					ui.TextInput(c, &f.state).Label("Absolute private state").MaxLength(4096)
					ui.TextInput(c, &f.path).Label("Relative text file (slash form)").MaxLength(1024)
					ui.Checkbox(c, &f.sqlite, "SQLite state")
					if !f.statusOnly {
						ui.Checkbox(c, &f.create, "Initialize this empty external state folder")
						ui.TextArea(c, &f.draft).Label("Exact replacement (local)").MaxLength(maxReviewBytes)
						if ui.Button(c.Key("selected-preview"), "Preview selected file").Clicked() {
							f.open(d.parent, false)
						}
					}
					ui.TextInput(c, &f.lookup).Label("Recorded run ID").MaxLength(256)
					if ui.Button(c.Key("selected-status"), "Check recorded status").Clicked() {
						f.open(d.parent, true)
					}
				})
			})
		default:
			ui.Row(c).Gap(8).Children(func() {
				if f.status == filePreviewReady {
					if ui.Button(c.Key("selected-approve"), "Approve exact draft").Clicked() {
						f.decide(d.parent, filereview.Approve)
					}
					if ui.Button(c.Key("selected-reject"), "Reject").Clicked() {
						f.decide(d.parent, filereview.Reject)
					}
				}
				if f.status == fileApproved && f.mayApply && ui.Button(c.Key("selected-apply"), "Apply exact draft").Clicked() {
					f.decide(d.parent, filereview.Apply)
				}
				if ui.Button(c.Key("selected-clear"), "Clear review").Clicked() {
					if f.home != nil && !f.home.owns(f, f.homeAt) {
						return
					}
					next := &filePanel{home: f.home, homeAt: f.homeAt, statusOnly: f.statusOnly}
					d.selected = next
					if f.home != nil {
						f.home.owner = next
					}
					c.Invalidate()
				}
			})
			ui.Scroll(c).Grow(1).Children(func() {
				ui.Column(c).Gap(6).Selectable().Children(func() {
					ui.Text(c, "Run: "+literal(f.snapshot.RunID))
					ui.Text(c, "Selected file: "+literal(f.selection.Target))
					if f.showing {
						ui.Text(c, "Before: "+literal(*f.snapshot.Before))
						ui.Text(c, "After: "+literal(*f.snapshot.After))
					}
				})
			})
		}
	})
	if f.pending != nil {
		c.After(pollInterval)
	}
}
