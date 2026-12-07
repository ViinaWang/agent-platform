package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/demo"
	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/review"
	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sessionview"
	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sendreview"
	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/workbench"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	pollInterval = 40 * time.Millisecond
	ready        = "Ready"
	streaming    = "Streaming"
	waiting      = "Approval needed"
	deciding     = "Recording decision"
	canceling    = "Canceling"
)

type desktop struct {
	home *homeRuntime
	homePanel *homePanel
	homeLookupEnv func(string) (string, bool)
	parent   context.Context
	run      *review.Session
	serial   uint64
	status   string
	snapshot review.Snapshot
	tail     demo.Tail
	draft    string // Local scratch input; never sent or persisted.
	local    *localReview
	selected *filePanel
	history  *sessionPanel
	sessionSend *sessionSendPanel
	workbench *workbenchPanel
}

func (d *desktop) start() {
	if d.run != nil {
		return
	}
	d.serial++
	d.tail = demo.Tail{}
	d.snapshot = review.Snapshot{}
	d.status = streaming
	d.run = review.Start(d.parent, fmt.Sprintf("desktop-%d", d.serial), review.Fixture())
}

func (d *desktop) pump() {
	// Bound work per frame independently of how quickly the mock provider
	// produces data. The one-slot bridge applies producer backpressure.
	for range 4 {
		if d.run == nil {
			return
		}
		u, ok := d.run.Poll()
		if !ok {
			return
		}
		switch {
		case u.Terminal != "":
			d.status = string(u.Terminal)
			d.snapshot = review.Snapshot{}
			d.run = nil
		case d.status == canceling:
			// An update already buffered before Cancel cannot reopen a gate.
		case u.Review.Digest != "":
			d.snapshot, d.status = u.Review, waiting
		default:
			d.tail.Add(u.Text)
		}
	}
}

func (d *desktop) choose(allow bool) {
	if d.status == waiting && d.run != nil && d.run.Decide(d.snapshot.Digest, allow) {
		d.status = deciding
	}
}

func (d *desktop) cancel() {
	if d.run != nil {
		d.status = canceling
		d.run.Cancel()
	}
}

// QuoteToGraphic escapes control and bidi formatting characters; the view
// displays exact review values as inert text, without Markdown or links.
func literal(s string) string { return strconv.QuoteToGraphic(s) }

func (d *desktop) view(c *ui.Context) {
	if d.homePanel != nil {
		d.homePanel.view(c)
		return
	}
	if d.sessionSend != nil {
		d.sessionSendView(c)
		return
	}
	if d.workbench != nil {
		d.workbenchView(c)
		return
	}
	if d.history != nil {
		d.sessionView(c)
		return
	}
	if d.selected != nil {
		d.selectedView(c)
		return
	}
	if d.local != nil {
		d.localView(c)
		return
	}
	d.pump()
	if d.status == "" {
		d.status = ready
	}
	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		ui.Text(c, "Personal Agent").FontSize(26).Bold()
		ui.Text(c, "Synthetic review only. No files are changed.")
		ui.TextInput(c, &d.draft).Label("Scratch input").Placeholder("Try typing here; nothing is sent").MaxLength(256)
		ui.Text(c, d.status).Bold()
		if d.status == waiting {
			ui.Text(c, "Review " + d.snapshot.Path)
			ui.Text(c, "Before: " + literal(d.snapshot.Before))
			ui.Text(c, "After: " + literal(d.snapshot.After))
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c.Key("approve"), "Approve once").Clicked() {
					d.choose(true)
				}
				if ui.Button(c.Key("deny"), "Decline").Clicked() {
					d.choose(false)
				}
			})
		}
		switch {
		case d.run == nil:
			if ui.Button(c.Key("start"), "Start review").Clicked() {
				d.start()
			}
			if ui.Button(c.Key("local"), "Workspace review").Clicked() {
				d.local = &localReview{}
				c.Invalidate()
			}
		case d.status != canceling:
			if ui.Button(c.Key("cancel"), "Cancel").Clicked() {
				d.cancel()
			}
		}
		if d.tail.Clipped() {
			ui.Text(c, fmt.Sprintf("Preview limit: last %d characters", demo.TailRunes))
		}
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Text(c, d.tail.String())
		})
	})
	if d.run != nil && d.status != waiting {
		c.After(pollInterval)
	}
}

func main() {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	d := &desktop{parent: ctx}
	title := "Personal Agent - Desktop fixture"
	if len(os.Args) == 1 {
		d.home, d.homeLookupEnv = &homeRuntime{}, os.LookupEnv
		d.homePanel = &homePanel{driver: d}
		title = "Personal Agent - Home"
	} else if len(os.Args) == 2 && os.Args[1] == "--review-fixture" {
		// Preserve the former no-argument synthetic desktop for developers.
	} else if len(os.Args) >= 2 && os.Args[1] == localSessionProviderFlag {
		setup, err := parseLocalSessionProviderLaunch(os.Args[2:], os.LookupEnv)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			fmt.Fprintln(os.Stderr, "Usage: pa-desktop --local-session-provider -state=ABS -session-id=ID -endpoint=HTTPS -model=MODEL [-max-completion-tokens=N] [-token-env=NAME]")
			os.Exit(2)
		}
		d.sessionSend = &sessionSendPanel{
			source: newBoundSessionSendSource(setup.client, setup.host, setup.sessionID, setup.route),
			route: setup.route, live: true,
		}
		title = "Personal Agent - Local session provider"
	} else if len(os.Args) == 2 && os.Args[1] == "--selected-file-review" {
		d.selected = &filePanel{}
		title = "Personal Agent - Selected file review"
	} else if len(os.Args) == 2 && os.Args[1] == "--sessions" {
		d.history = &sessionPanel{source: sessionview.Fixture{}}
		title = "Personal Agent - Sessions"
	} else if len(os.Args) == 2 && isSessionSendFixture(os.Args[1]) {
		d.sessionSend = &sessionSendPanel{source: sendreview.NewFixture(sessionSendScenario(os.Args[1])), route: sendreview.FixtureRoute()}
		title = "Personal Agent - Session send fixture"
	} else if len(os.Args) == 2 && os.Args[1] == "--local-sessions" {
		d.history = &sessionPanel{local: &localSessionPanel{}}
		title = "Personal Agent - Local sessions"
	} else if len(os.Args) == 2 && os.Args[1] == "--workbench" {
		d.workbench = &workbenchPanel{source: workbench.Fixture{}, fixture: workbench.FixtureRoot()}
		title = "Personal Agent - Workbench"
	} else if len(os.Args) == 2 && isWorkbenchReviewFixture(os.Args[1]) {
		d.workbench = &workbenchPanel{source: workbench.Fixture{}, fixture: workbench.FixtureRoot(),
			reviewSource: &fixtureWorkbenchReview{scenario: os.Args[1]}}
		title = "Personal Agent - Workbench review fixture"
	} else if len(os.Args) == 2 && os.Args[1] == "--local-workbench" {
		source := &localWorkbenchSource{}
		d.workbench = &workbenchPanel{source: source, reviewSource: source}
		title = "Personal Agent - Local workspace"
		defer func() {
			stop()
			source.Close()
		}()
	}
	defer d.cancel()
	mygo.App.WhenReady(func() {
		options := mygo.WindowOptions{
			Title: title, Width: 640, Height: 480,
			Content: ui.View(d.view),
		}
		if d.selected != nil || d.history != nil {
			options.Height = 700
		}
		if d.workbench != nil || d.sessionSend != nil {
			options.Width, options.Height = 780, 720
		}
		if d.home != nil {
			options.Width, options.Height = 960, 720
		}
		window := mygo.NewWindow(options)
		window.OnClosed(func() { d.cancel(); d.closeHome(); stop() })
	})
	if err := mygo.App.Run(); err != nil {
		d.cancel()
		log.Fatal(err)
	}
}
