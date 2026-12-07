package main

import (
	"context"

	"github.com/ViinaWang/agent-platform/internal/pa/run"
	"github.com/ViinaWang/agent-platform/internal/pa/workspacedemo"
)

type demoHost struct{ decision run.Decision }

func (h demoHost) Propose(ctx context.Context, _ run.Proposal) (run.Decision, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return h.decision, nil
}

func streamDemo(seed uint64, replacement *string) (run.ScriptedProvider, error) {
	return workspacedemo.ScriptDemo(seed, replacement)
}
