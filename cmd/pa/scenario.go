package main

import (
	"context"
	"encoding/json"

	"github.com/ViinaWang/agent-platform/internal/pa/run"
)

type demoHost struct{ decision run.Decision }

func (h demoHost) Propose(ctx context.Context, _ run.Proposal) (run.Decision, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return h.decision, nil
}

func streamDemo(seed uint64, proposal bool) (run.ScriptedProvider, error) {
	chunks := run.Demo(seed).Chunks
	var script run.ScriptedProvider
	rows := []map[string]any{{"type": "delta", "text": chunks[0]}}
	if proposal {
		rows = append(rows, map[string]any{"type": "proposal", "path": "README.md", "replacement": "Synthetic documentation only.\n"})
	}
	for _, chunk := range chunks[1:] {
		rows = append(rows, map[string]any{"type": "delta", "text": chunk})
	}
	rows = append(rows, map[string]any{"type": "stop"})
	for i, row := range rows {
		row["seq"] = i + 1
		line, err := json.Marshal(row)
		if err != nil {
			return run.ScriptedProvider{}, err
		}
		// Split the first token and the terminating newline from the frame
		// body to exercise incremental input on the executable path.
		script.Fragments = append(script.Fragments, string(line[:1]), string(line[1:]), "\n")
	}
	return script, nil
}
