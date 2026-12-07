package main

import (
	"fmt"
	"log"
	"time"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/demo"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const interval = 180 * time.Millisecond

type desktop struct {
	run   demo.Session
	draft string // Local input sample only; never submitted to a service.
	next  time.Time
}

func (d *desktop) view(c *ui.Context) {
	now := c.Now()
	if d.run.Phase() == demo.Running {
		if !now.Before(d.next) {
			d.run.Tick()
			d.next = now.Add(interval)
		}
		if d.run.Phase() == demo.Running {
			c.After(d.next.Sub(now))
		}
	}
	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		ui.Text(c, "Personal Agent").FontSize(26).Bold()
		ui.Text(c, "Local simulation · no model, network tools or filesystem actions")
		ui.TextInput(c, &d.draft).Label("Scratch input").Placeholder("Try typing here; nothing is sent").MaxLength(256)
		ui.Text(c, string(d.run.Phase())).Bold()
		switch d.run.Phase() {
		case demo.Waiting:
			ui.Text(c, "Allow the fixture to display more sample text?")
			ui.Row(c).Gap(8).Children(func() {
				if ui.PrimaryButton(c.Key("allow"), "Allow once").Clicked() {
					d.next = now.Add(interval)
					d.run.Decide(true)
					c.After(interval)
				}
				if ui.Button(c.Key("deny"), "Decline").Clicked() {
					d.run.Decide(false)
				}
			})
		case demo.Running:
		default:
			if ui.PrimaryButton(c.Key("start"), "Start demo").Clicked() {
				d.next = now.Add(interval)
				d.run.Start()
				c.After(interval)
			}
		}
		if d.run.Phase() == demo.Running || d.run.Phase() == demo.Waiting {
			if ui.Button(c.Key("cancel"), "Cancel").Clicked() {
				d.run.Cancel()
			}
		}
		if d.run.Clipped() {
			ui.Text(c, fmt.Sprintf("Preview limit: last %d characters", demo.TailRunes))
		}
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Text(c, d.run.Text())
		})
	})
}

func main() {
	d := &desktop{}
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title: "Personal Agent - Desktop fixture", Width: 640, Height: 480,
			Content: ui.View(d.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
