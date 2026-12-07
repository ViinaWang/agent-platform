// Command pa streams a deterministic Personal Agent demo as JSON Lines.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/ViinaWang/agent-platform/internal/contract"
	"github.com/ViinaWang/agent-platform/internal/pa/run"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if code := command(ctx, os.Args[1:], os.Stdout, os.Stderr); code != 0 {
		stop()
		os.Exit(code)
	}
}

func command(parent context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "history" {
		return historyCommand(parent, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "tree" {
		return treeCommand(parent, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "model" {
		return runModelCommand(parent, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "review-file" {
		return runFileReviewCommand(parent, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "sessions" {
		return runSessionsCommand(parent, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "workspace" {
		return workspaceCommand(parent, args[1:], stdout, stderr)
	}
	flags := flag.NewFlagSet("pa", flag.ContinueOnError)
	flags.SetOutput(stderr)
	seed := flags.Uint64("seed", 0, "mock fixture seed")
	cancelAfter := flags.Int("cancel-after", -1, "cancel after this many deltas; -1 disables")
	scenario := flags.String("scenario", "", "mock proposal decision: approve, reject or suspend; no workspace edits")
	wsAction := flags.String("workspace-demo", "", "disposable README workflow: init, preview, approve, reject, apply, status")
	wsDir := flags.String("workspace", "", "absolute disposable workspace directory")
	wsState := flags.String("state", "", "absolute dedicated demo state directory")
	wsBackend := flags.String("state-backend", "", "workspace state backend: files (default) or sqlite")
	wsID := flags.String("run-id", "", "host-selected review identity")
	wsVersion := flags.String("expect-version", "", "exact reviewed version in approve/reject/apply")
	useTeam := flags.Bool("team-draft", false, "allow two fixed read-only workers for this disposable review")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || *cancelAfter < -1 {
		fmt.Fprintln(stderr, "unexpected arguments; see -help")
		return 2
	}
	if *wsAction != "" {
		if *scenario != "" || *seed != 0 || *cancelAfter != -1 {
			fmt.Fprintln(stderr, "workspace demo cannot be combined with streaming fixture options")
			return 2
		}
		return workspaceDemo(parent, workspaceArgs{action: *wsAction, dir: *wsDir, state: *wsState, runID: *wsID, version: *wsVersion, backend: *wsBackend, useTeam: *useTeam}, stdout, stderr)
	}
	if *wsDir != "" || *wsState != "" || *wsBackend != "" || *wsID != "" || *wsVersion != "" || *useTeam {
		fmt.Fprintln(stderr, "workspace arguments require -workspace-demo")
		return 2
	}
	decision := run.Decision(*scenario)
	if decision != "" && decision != run.Approve && decision != run.Reject && decision != run.Suspend {
		fmt.Fprintln(stderr, "invalid scenario; use approve, reject or suspend")
		return 2
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	n := 0
	enc := json.NewEncoder(stdout)
	emit := func(e contract.Event) error {
		if err := enc.Encode(e); err != nil {
			return err
		}
		if e.Kind == contract.Delta {
			n++
		}
		if n == *cancelAfter {
			cancel()
		}
		return nil
	}
	var result run.Result
	var replacement *string
	if decision != "" {
		mockReplacement := "Synthetic documentation only.\n"
		replacement = &mockReplacement
	}
	scripted, err := streamDemo(*seed, replacement)
	if err == nil {
		var host run.Host
		if decision != "" {
			host = demoHost{decision}
		}
		result, err = run.ExecuteProvider(ctx, "pa-demo", scripted, host, emit)
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if result.Phase == run.Suspended {
		fmt.Fprintln(stderr, "mock proposal suspended; no changes applied")
		return 75
	}
	if result.LastDecision != "" {
		fmt.Fprintf(stderr, "mock decision: %s; no changes applied\n", result.LastDecision)
	}
	return 0
}
