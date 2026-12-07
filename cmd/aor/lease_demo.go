package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/ViinaWang/agent-platform/internal/aor/leases"
)

func leaseDemoCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("aor lease-demo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "lease-demo takes no positional arguments")
		return 2
	}
	r, err := leases.Demonstrate()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := ctx.Err(); err != nil {
		fmt.Fprintln(stderr, err)
		return 130
	}
	if err := json.NewEncoder(stdout).Encode(r); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
