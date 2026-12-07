package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/ViinaWang/agent-platform/internal/pa/team"
)

func treeCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("pa tree", flag.ContinueOnError)
	flags.SetOutput(stderr)
	rawRoles := flags.String("roles", "", "explicitly allowed fixture workers: structure,copy (or one role)")
	count := flags.Int("max-children", 2, "child count cap, at most 2")
	budget := flags.Int("budget", 2, "shared fixture work-unit budget, at most 2")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *rawRoles == "" || flags.NArg() != 0 {
		fmt.Fprintln(stderr, "explicit -roles is required; no positional inputs")
		return 2
	}
	var roles []team.Role
	for _, role := range strings.Split(*rawRoles, ",") {
		roles = append(roles, team.Role(role))
	}
	report, err := team.Run(ctx, team.Permit{Roles: roles, MaxChildren: *count, WorkBudget: *budget})
	if writeErr := json.NewEncoder(stdout).Encode(report); writeErr != nil {
		fmt.Fprintln(stderr, writeErr)
		return 1
	}
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return 130
	case errors.Is(err, team.ErrScope), errors.Is(err, team.ErrLimit):
		fmt.Fprintln(stderr, err)
		return 3
	case err != nil:
		fmt.Fprintln(stderr, err)
		return 1
	default:
		return 0
	}
}
