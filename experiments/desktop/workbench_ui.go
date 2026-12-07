package main

import (
	"context"
	"fmt"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sessionview"
	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/workbench"
	"github.com/egoist/mygo/ui"
)

type workbenchReply struct {
	lease homeLease
	request workbench.Request
	scope workbench.Scope
	page workbench.Page
	evidence workbench.Evidence
	err error
}

type workbenchPanel struct {
	home *homeRuntime
	homeAt homeGeneration
	source workbench.Source
	fixture, root, query string
	model workbench.Model
	pending <-chan workbenchReply
	stop context.CancelFunc
	reviewSource workbenchReviewSource
	review *workbenchReviewPanel
}

func (w *workbenchPanel) abandon() {
	if w.stop != nil {
		w.stop()
	}
	w.pending, w.stop = nil, nil
}

func (w *workbenchPanel) request(parent context.Context, req workbench.Request, ok bool) {
	if w.home != nil && (!w.home.owns(w, w.homeAt) || w.pending != nil) {
		return
	}
	if !ok {
		if !w.model.Pending() {
			w.abandon()
		}
		return
	}
	if w.home != nil && req.Action == workbench.Choose {
		chosen, err := ValidateWorkspace(WorkspaceSetup{Root: req.Root})
		if err != nil || chosen.Root != req.Root {
			w.model.Reject(req)
			return
		}
		// Choosing a root is an explicit replacement, not an inferred reopen.
		reset, err := w.home.nav.ResetScope(w.homeAt, true)
		if err != nil {
			w.model.Reject(req)
			return
		}
		w.homeAt = reset.Generation
	}
	parent, lease, started := beginHomeAction(w.home, w, w.homeAt, parent, homeRead)
	if !started {
		w.model.Reject(req)
		return
	}
	w.abandon()
	ctx, stop := context.WithCancel(parent)
	ch := make(chan workbenchReply, 1)
	w.pending, w.stop = ch, stop
	source := w.source
	go func() {
		out := workbenchReply{request: req, lease: lease}
		switch req.Action {
		case workbench.Choose:
			out.scope, out.err = source.OpenRoot(ctx, req.Root)
		case workbench.Browse:
			out.page, out.err = source.Browse(ctx, req.Scope, req.Dir, workbench.MaxRows)
		case workbench.Search:
			out.page, out.err = source.Search(ctx, req.Scope, req.Query, workbench.MaxRows)
		case workbench.Capture:
			out.evidence, out.err = source.Capture(ctx, req.Scope, req.Selection)
		}
		ch <- out
	}()
}

func (w *workbenchPanel) poll() {
	select {
	case reply := <-w.pending:
		land := finishHomeAction(w.home, reply.lease, false)
		w.abandon()
		if !land {
			w.model.Reject(reply.request)
			return
		}
		switch {
		case reply.err != nil:
			w.model.Reject(reply.request)
		case reply.request.Action == workbench.Choose:
			w.model.SetScope(reply.request, reply.scope)
			if w.home != nil && w.model.Scope == reply.scope && w.model.Scope.ID != "" {
				bound, err := w.home.nav.BindWorkspace(reply.lease.Generation())
				if err != nil {
					w.model = workbench.Model{}
				} else {
					w.homeAt = bound.Generation
				}
			}
		case reply.request.Action == workbench.Capture:
			w.model.SetEvidence(reply.request, reply.evidence)
		default:
			w.model.SetPage(reply.request, reply.page)
		}
	default:
	}
}

func (d *desktop) workbenchView(c *ui.Context) {
	w := d.workbench
	w.poll()
	if w.review != nil {
		d.workbenchReviewView(c, w.review)
		return
	}
	ui.Column(c).Fill().Padding(20).Gap(8).Children(func() {
		ui.Text(c, "Workspace workbench").FontSize(26).Bold()
		if w.reviewSource != nil && w.fixture == "" {
			ui.Text(c, "Browse and select locally. File changes require a separate approved review.")
		} else {
			ui.Text(c, "Read only. Evidence is not attached or sent.")
		}
		if w.fixture != "" {
			ui.Text(c, "Fixture root: "+w.fixture)
		}
		ui.TextInput(c, &w.root).Label("Absolute workspace path").Placeholder("Absolute workspace path").MaxLength(workbench.MaxRootBytes)
		ui.Row(c).Gap(8).Children(func() {
			if (w.home == nil || w.pending == nil) && ui.Button(c.Key("choose-root"), "Choose root").Clicked() {
				req, ok := w.model.BeginChoose(w.root)
				w.request(d.parent, req, ok)
			}
			if w.model.Pending() && ui.Button(c.Key("cancel-workbench"), "Cancel request").Clicked() {
				if w.home != nil {
					_ = w.home.cancel(w.homeAt)
				} else {
					w.abandon()
				}
				w.model.Cancel()
			}
		})
		status := w.model.Status
		if status == "" {
			status = workbench.ChoosePrompt
		}
		ui.Text(c, status).Bold()
		if w.model.Scope.ID == "" {
			return
		}
		ui.Text(c, "Active root: "+literal(w.model.Scope.DisplayRoot))
		if w.root != w.model.Scope.InputRoot {
			ui.Text(c, "Path edited. Choose root to switch scope.")
			return
		}
		if !w.model.Pending() && (w.home == nil || w.pending == nil) {
			ui.TextInput(c, &w.query).Label("Search text").Placeholder("Search text").MaxLength(workbench.MaxQueryBytes)
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c.Key("browse-root"), "Browse root").Clicked() {
					req, ok := w.model.BeginBrowse(".")
					w.request(d.parent, req, ok)
				}
				if ui.Button(c.Key("search-root"), "Search root").Clicked() {
					req, ok := w.model.BeginSearch(w.query)
					w.request(d.parent, req, ok)
				}
				if w.reviewSource != nil && w.model.Selected.ScopeID == w.model.Scope.ID &&
					ui.Button(c.Key("open-evidence-review"), "Review selected evidence").Clicked() {
					var at homeGeneration
					if w.home != nil {
						if !w.home.owns(w, w.homeAt) {
							return
						}
						linked, err := w.home.nav.OpenLinkedReview(w.homeAt, false)
						if err != nil {
							w.home.notice = "Open an exact local workspace before reviewing evidence."
							return
						}
						at = linked.Generation
					}
					p := &workbenchReviewPanel{home: w.home, homeAt: at, source: w.reviewSource, scope: w.model.Scope,
						evidence: w.model.Selected, fixture: w.fixture != ""}
					w.review = p
					if w.home != nil {
						w.home.owner = p
					}
					c.Invalidate()
				}
				if w.model.Selected.ScopeID != "" && ui.Button(c.Key("clear-selection"), "Clear selected evidence").Clicked() {
					w.model.ClearEvidence()
				}
			})
		}
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Gap(8).Children(func() {
				d.renderEvidence(c, w.model.Selected)
				if w.model.Results.ScopeID == "" {
					return
				}
				if w.model.Results.Query == "" {
					ui.Text(c, "Folder: "+w.model.Results.Dir).Bold()
				} else {
					ui.Text(c, "Search results: "+literal(w.model.Results.Query)).Bold()
				}
				if w.model.Results.Truncated {
					ui.Text(c, "Results truncated. Narrow the search or browse a folder.").Bold()
				}
				for _, row := range w.model.Results.Rows {
					key := struct{ path string; line int }{row.Path, row.Line}
					ui.Column(c.Key(key)).Gap(4).Children(func() {
						d.renderWorkbenchRow(c, row)
					})
				}
			})
		})
	})
	if w.pending != nil {
		c.After(pollInterval)
	}
}

func (d *desktop) renderWorkbenchRow(c *ui.Context, row workbench.Row) {
	w := d.workbench
	loc := row.Path
	action := "Select first line: " + loc
	if row.Directory {
		action = "Open folder: " + loc
	} else if row.Line > 0 {
		loc += fmt.Sprintf(":%d", row.Line)
		action = "Select evidence: " + loc
	}
	ui.Text(c, loc).Bold()
	if row.Snippet != "" {
		ui.Text(c, sessionview.Display(row.Snippet, workbench.MaxSnippetRunes))
	}
	if row.Truncated {
		ui.Text(c, "Snippet truncated")
	}
	if w.model.Pending() || (w.home != nil && w.pending != nil) || !ui.Button(c, action).Clicked() {
		return
	}
	if row.Directory {
		req, ok := w.model.BeginBrowse(row.Path)
		w.request(d.parent, req, ok)
	} else {
		req, ok := w.model.BeginCapture(row)
		w.request(d.parent, req, ok)
	}
}

func (d *desktop) renderEvidence(c *ui.Context, e workbench.Evidence) {
	if e.ScopeID == "" {
		return
	}
	ui.Column(c).Gap(4).Selectable().Children(func() {
		ui.Text(c, fmt.Sprintf("Selected evidence: %s, lines %d-%d", e.Path, e.StartLine, e.EndLine)).Bold()
		ui.Text(c, "Local selection only. Nothing attached or sent.")
		ui.Text(c, sessionview.Display(e.Excerpt, workbench.MaxExcerptBytes))
		ui.Text(c, "Source SHA-256: "+e.SourceDigest)
	})
}
