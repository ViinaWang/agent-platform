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

func proposalDemo(seed uint64) (run.ScriptedProvider, error) {
	chunks := run.Demo(seed).Chunks
	var script run.ScriptedProvider
	for _, row := range []map[string]any{
		{"seq": 1, "type": "delta", "text": chunks[0]},
		{"seq": 2, "type": "proposal", "path": "README.md", "replacement": "Synthetic documentation only.\n"},
		{"seq": 3, "type": "delta", "text": chunks[1]},
		{"seq": 4, "type": "delta", "text": chunks[2]},
		{"seq": 5, "type": "stop"},
	} {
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
