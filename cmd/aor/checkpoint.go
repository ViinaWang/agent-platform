package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ViinaWang/agent-platform/internal/aor/kernel"
)

type checkpointReport struct {
	Tick     int64               `json:"tick"`
	Tasks    int   `json:"tasks"`
	Active   int   `json:"active"`
	Events   int   `json:"events"`
	Done     int   `json:"done"`
	Canceled int   `json:"canceled"`
	Failed   int   `json:"failed,omitempty"`
	Budget   *kernel.BudgetUsage `json:"budget,omitempty"`
}

func checkpointCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "save" && args[0] != "resume") {
		fmt.Fprintln(stderr, "expected checkpoint save or checkpoint resume")
		return 2
	}
	mode := args[0]
	fs := flag.NewFlagSet("aor checkpoint "+mode, flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("file", "", "checkpoint path (save never replaces an existing path)")
	after := 2
	var fail, budgeted, cancel bool
	if mode == "save" {
		fs.BoolVar(&fail, "fail-leaf", false, "inject a deterministic failure before the join")
		fs.IntVar(&after, "after", 2, "dispatches before saving (0 to 4)")
		fs.BoolVar(&budgeted, "budgeted", false, "apply the example's exact synthetic step and slot limits")
	} else {
		fs.BoolVar(&cancel, "cancel", false, "cancel restored tasks instead of dispatching them")
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 || *path == "" || after < 0 || after > 4 {
		fmt.Fprintln(stderr, "expected -file and, for save, optional -after between 0 and 4")
		return 2
	}
	var k *kernel.Kernel
	var err error
	switch mode {
	case "save":
		k, err = saveExample(ctx, *path, after, fail, budgeted)
	case "resume":
		k, err = loadCheckpoint(*path)
		if err == nil {
			if cancel {
				k.CancelAll()
			} else {
				err = k.Run(ctx)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return 130
		}
		return 1
	}
	r := checkpointReport{Tick: k.Now(), Tasks: k.Count(), Active: k.Active(), Events: len(k.Events())}
	for id := 1; id <= k.Count(); id++ {
		task, _ := k.Task(id)
		if task.State == kernel.Done {
			r.Done++
		} else if task.State == kernel.Canceled {
			r.Canceled++
		} else if task.State == kernel.Failed {
			r.Failed++
		}
	}
	if usage, enabled := k.Budget(); enabled {
		r.Budget = &usage
	}
	if err := json.NewEncoder(stdout).Encode(r); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func saveExample(ctx context.Context, path string, after int, fail, budgeted bool) (*kernel.Kernel, error) {
	var k *kernel.Kernel
	var err error
	if budgeted {
		k, err = kernel.NewWithBudget(2, kernel.BudgetLimits{Steps: 4, AgentSlots: 2})
	} else {
		k, err = kernel.New(2)
	}
	if err != nil {
		return nil, err
	}
	if _, err := k.Submit(kernel.Program{Depth: 1, Delay: 3, Fail: fail}); err != nil {
		return nil, err
	}
	for i := 0; i < after; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !k.Step() && (!k.WakeNext() || !k.Step()) {
			return nil, errors.New("example cannot dispatch another step")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := publishCheckpoint(k, path); err != nil {
		return nil, err
	}
	return k, nil
}

// Publish only a synced, closed file. Linking from a sibling temp file avoids
// partially written destinations and never clobbers a user-selected path.
func publishCheckpoint(k *kernel.Kernel, path string) error {
	b, err := k.Checkpoint()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".aor-checkpoint-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(b); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Link(tmp.Name(), path)
}

func loadCheckpoint(path string) (*kernel.Kernel, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("checkpoint must be a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return kernel.Restore(f)
}
