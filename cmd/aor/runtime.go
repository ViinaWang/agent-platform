package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/ViinaWang/agent-platform/internal/aor/kernel"
)

func runtimeCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("aor runtime", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var s kernel.Scenario
	fs.StringVar(&s.Name, "workload", "join", "simulated workload: sleep, join, or fault")
	fs.IntVar(&s.Roots, "tasks", 2, "number of logical roots")
	fs.IntVar(&s.Capacity, "capacity", 128, "maximum live tasks, including sleepers and parents")
	fs.Uint64Var(&s.Seed, "seed", 0, "repeatable delay and fault selection")
	fs.IntVar(&s.CancelAfter, "cancel-after", -1, "cancel after N dispatches (-1 disables)")
	var budget kernel.BudgetLimits
	fs.IntVar(&budget.Steps, "step-budget", 0, "lifetime dispatch budget (requires -agent-budget)")
	fs.IntVar(&budget.AgentSlots, "agent-budget", 0, "planned/live agent slot budget (requires -step-budget)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) { return 0 }
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected positional argument")
		return 2
	}
	budgetConfigured := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "step-budget" || f.Name == "agent-budget" {
			budgetConfigured = true
		}
	})
	if budgetConfigured {
		s.Budget = &budget
	}
	r, err := kernel.Exercise(ctx, s)
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		fmt.Fprintln(stderr, err)
		if errors.Is(err, kernel.ErrInvalid) || errors.Is(err, kernel.ErrFull) || errors.Is(err, kernel.ErrBudgetExhausted) { return 2 }
		return 1
	}
	if err := json.NewEncoder(stdout).Encode(r); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err != nil { return 130 }
	return 0
}
