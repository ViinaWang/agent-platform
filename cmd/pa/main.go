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
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	n := 0
	enc := json.NewEncoder(stdout)
	err := run.Execute(ctx, "pa-demo", run.Demo(*seed), func(e contract.Event) error {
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
	})
	if errors.Is(err, context.Canceled) {
		return 130
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
