package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/ViinaWang/agent-platform/internal/pa/workspacedemo"
)

type workspaceArgs struct {
	action, dir, state, runID, version, backend string
	useTeam bool
}

func workspaceDemo(ctx context.Context, a workspaceArgs, stdout, stderr io.Writer) int {
	r, err := workspacedemo.Execute(ctx, workspacedemo.Location{
		Dir: a.dir, StateDir: a.state, Backend: a.backend,
	}, workspacedemo.Request{
		Action: workspacedemo.Action(a.action), RunID: a.runID,
		Version: a.version, UseTeam: a.useTeam,
	})
	code := 0
	switch {
	case errors.Is(err, workspacedemo.ErrRequest):
		fmt.Fprintln(stderr, err)
		return 2
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return 130
	case workspacedemo.IsRefusal(err):
		fmt.Fprintln(stderr, err)
		code = 3
	case err != nil:
		fmt.Fprintln(stderr, err)
		if r.State == "" {
			return 1
		}
		code = 1
	}
	if err := json.NewEncoder(stdout).Encode(r); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return code
}
