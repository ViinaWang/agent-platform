// Command aor prints a single-executor runtime exercise as JSON Lines.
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

	"github.com/ViinaWang/agent-platform/internal/aor/scheduler"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if code := command(ctx, os.Args[1:], os.Stdout, os.Stderr); code != 0 {
		stop()
		os.Exit(code)
	}
}

func command(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "runtime":
			return runtimeCommand(ctx, args[1:], stdout, stderr)
		case "checkpoint":
			return checkpointCommand(ctx, args[1:], stdout, stderr)
		case "load-report":
			return loadReportCommand(ctx, args[1:], stdout, stderr)
		case "lease-demo":
			return leaseDemoCommand(ctx, args[1:], stdout, stderr)
		}
	}
	flags := flag.NewFlagSet("aor", flag.ContinueOnError)
	flags.SetOutput(stderr)
	tasks := flags.Int("tasks", 2, "number of simulated tasks")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || *tasks < 1 || *tasks > scheduler.MaxTasks {
		fmt.Fprintf(stderr, "expected -tasks between 1 and %d with no positional arguments\n", scheduler.MaxTasks)
		return 2
	}
	enc := json.NewEncoder(stdout)
	err := scheduler.Demonstrate(ctx, *tasks, func(tr scheduler.Transition) error { return enc.Encode(tr) })
	if errors.Is(err, context.Canceled) {
		return 130
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
