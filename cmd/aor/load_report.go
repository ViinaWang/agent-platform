package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/ViinaWang/agent-platform/internal/aor/loadprobe"
)

func loadReportCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("aor load-report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scenario := fs.String("scenario", "wait", "simulated workload: wait, overload or cancel")
	tasks := fs.Int("tasks", 100, "fixed workload size: 100, 1000 or 10000")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected positional argument")
		return 2
	}
	report, err := loadprobe.Run(ctx, *scenario, *tasks)
	if err != nil {
		fmt.Fprintln(stderr, err)
		switch {
		case errors.Is(err, loadprobe.ErrUsage):
			return 2
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return 130
		default:
			return 1
		}
	}
	if err := ctx.Err(); err != nil {
		fmt.Fprintln(stderr, err)
		return 130
	}
	if err := json.NewEncoder(stdout).Encode(report); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
