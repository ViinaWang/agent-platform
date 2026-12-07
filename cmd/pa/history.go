package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"path/filepath"

	"github.com/ViinaWang/agent-platform/internal/contract"
	"github.com/ViinaWang/agent-platform/internal/pa/history"
	"github.com/ViinaWang/agent-platform/internal/pa/run"
)

func historyCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "-help" {
		fmt.Fprintln(stderr, "usage: pa history {init|fixture|list|status|read} -state ABSOLUTE_DIR [flags]")
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	action := args[0]
	flags := flag.NewFlagSet("pa history "+action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	state := flags.String("state", "", "absolute dedicated private history directory")
	session := flags.Uint64("session", 0, "numeric session identity")
	runID := flags.Uint64("run", 0, "numeric run identity returned by fixture")
	after := flags.Uint64("after", 0, "exclusive cursor returned by list/read")
	limit := flags.Int("limit", 25, "list/read page size (1-100)")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(stderr)
			flags.PrintDefaults()
			return 0
		}
		fmt.Fprintln(stderr, "invalid history flags; see pa history -help")
		return 2
	}
	valid := filepath.IsAbs(*state) && flags.NArg() == 0 && *session <= math.MaxInt64 && *runID <= math.MaxInt64 &&
		*after <= math.MaxInt64 && *limit >= 1 && *limit <= history.MaxPage
	switch action {
	case "init":
		valid = valid && *session == 0 && *runID == 0 && *after == 0 && *limit == 25
	case "fixture":
		valid = valid && *session != 0 && *runID == 0 && *after == 0 && *limit == 25
	case "list":
		valid = valid && *session != 0 && *runID == 0
	case "status":
		valid = valid && *session != 0 && *runID != 0 && *after == 0 && *limit == 25
	case "read":
		valid = valid && *session != 0 && *runID != 0 && *after <= history.MaxEvents
	default:
		valid = false
	}
	if !valid {
		fmt.Fprintln(stderr, "invalid history invocation; use an absolute state directory and the appropriate session, run and cursor")
		return 2
	}
	store, err := history.Open(ctx, *state, action == "init")
	if err != nil {
		return historyError(stderr, err)
	}
	defer store.Close()
	var reply any
	switch action {
	case "init":
		reply = struct{ State string `json:"state"` }{State: "initialized"}
	case "fixture":
		reply, err = historyFixture(ctx, store, *session)
	case "list":
		reply, err = store.List(ctx, *session, *after, *limit)
	case "status":
		reply, err = store.Status(ctx, *session, *runID)
	case "read":
		reply, err = store.Read(ctx, *session, *runID, *after, *limit)
	}
	if err != nil {
		return historyError(stderr, err)
	}
	if err := json.NewEncoder(stdout).Encode(reply); err != nil {
		fmt.Fprintln(stderr, "could not write history reply")
		return 1
	}
	return 0
}

func historyError(stderr io.Writer, err error) int {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return 130
	case errors.Is(err, history.ErrCorrupt):
		fmt.Fprintln(stderr, history.ErrCorrupt)
	case errors.Is(err, history.ErrInvalid):
		fmt.Fprintln(stderr, history.ErrInvalid)
		return 2
	case errors.Is(err, history.ErrNotFound):
		fmt.Fprintln(stderr, history.ErrNotFound)
		return 3
	default:
		// Do not emit database paths, SQL diagnostics or provider data.
		fmt.Fprintln(stderr, "history store unavailable")
	}
	return 1
}

func historyFixture(ctx context.Context, store *history.Store, session uint64) (history.Summary, error) {
	var latest history.Summary
	script, err := streamDemo(0, nil)
	if err != nil {
		return latest, err
	}
	_, err = run.ExecuteProvider(ctx, "history-fixture", script, nil, func(e contract.Event) error {
		var writeErr error
		if e.Kind == contract.Started {
			latest, writeErr = store.Begin(ctx, session)
		} else {
			// Deliberate metadata projection: e.Text and e.RunID never enter
			// the store; no tool/provider frame is persisted or replayed.
			latest, writeErr = store.Append(ctx, session, latest.Run, e.Seq, history.Kind(e.Kind))
		}
		return writeErr
	})
	return latest, err
}
