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
	flags := flag.NewFlagSet("pa", flag.ContinueOnError)
	flags.SetOutput(stderr)
	seed := flags.Uint64("seed", 0, "mock fixture seed")
	cancelAfter := flags.Int("cancel-after", -1, "cancel after this many deltas; -1 disables")
	scenario := flags.String("scenario", "", "mock proposal decision: approve, reject or suspend; no workspace edits")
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
	var err error
	var result run.Result
	if decision == "" {
		err = run.Execute(ctx, "pa-demo", run.Demo(*seed), emit)
	} else {
		var scripted run.ScriptedProvider
		scripted, err = proposalDemo(*seed)
		if err == nil {
			result, err = run.ExecuteProvider(ctx, "pa-demo", scripted, demoHost{decision}, emit)
		}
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
