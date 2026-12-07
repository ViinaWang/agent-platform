package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ViinaWang/agent-platform/internal/pa/filereview"
	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
)

func runFileReviewCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return fileReviewCommand(ctx, args, os.Stdin, stdout, stderr)
}

func fileReviewCommand(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("pa review-file", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	action := flags.String("action", "", "preview, approve, reject, apply, or status")
	dir := flags.String("workspace", "", "absolute selected local workspace root")
	state := flags.String("state", "", "absolute dedicated private state folder outside workspace")
	target := flags.String("target", "", "existing slash-form workspace-relative text file")
	backend := flags.String("state-backend", "", "explicit files or sqlite state backend")
	create := flags.Bool("init-state", false, "initialize empty external state for preview only")
	id := flags.String("run-id", "", "explicit review identity for preview/status")
	token := flags.String("review-token", "", "exact opaque review reference returned by preview")
	draft := flags.Bool("draft-stdin", false, "read the explicit bounded replacement from stdin")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(stderr)
			fmt.Fprintln(stderr, "pa review-file: local one-file review, no model or network")
			flags.PrintDefaults()
			return 0
		}
		fmt.Fprintln(stderr, "invalid review flags; read -help")
		return 2
	}
	op := filereview.Action(*action)
	if flags.NArg() != 0 || !filepath.IsAbs(*dir) || !filepath.IsAbs(*state) ||
		!fs.ValidPath(*target) || *target == "." || len(*target) > 1024 ||
		(*backend != "sqlite" && *backend != "files") || (*create && op != filereview.Preview) {
		fmt.Fprintln(stderr, "select an absolute workspace and external state, one relative file, and explicit state backend")
		return 2
	}

	req := filereview.Request{Action: op, RunID: *id}
	if !bindFileReviewFlags(&req, *target, *token, *draft) {
		fmt.Fprintln(stderr, "preview needs a run ID and -draft-stdin; status needs only a run ID; approve/reject/apply need the preview token and exact draft")
		return 2
	}
	if ctx.Err() != nil {
		return 130
	}
	if *draft {
		if closer, ok := stdin.(io.Closer); ok {
			stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
			defer stop()
		}
		b, err := io.ReadAll(io.LimitReader(stdin, filereview.MaxDraftBytes+1))
		if ctx.Err() != nil {
			return 130
		}
		if err != nil {
			fmt.Fprintln(stderr, "could not read the explicit stdin draft")
			return 1
		}
		value := string(b)
		if !policy.Text(value) {
			fmt.Fprintln(stderr, "provide a bounded valid UTF-8 replacement")
			return 2
		}
		req.Draft = &value
	}

	out, err := filereview.Execute(ctx, filereview.Selection{
		Root: *dir, State: *state, Target: *target, Backend: *backend, Create: *create,
	}, req)
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		fmt.Fprintln(stderr, "review interrupted; check recorded status before another action")
		return 130
	}
	if out.RunID != "" {
		if encErr := json.NewEncoder(stdout).Encode(out); encErr != nil {
			fmt.Fprintln(stderr, "could not write review result; check recorded status")
			return 1
		}
	}
	switch {
	case errors.Is(err, filereview.ErrRequest):
		fmt.Fprintln(stderr, "invalid review scope, reference, or draft")
		return 2
	case out.State == journal.Uncertain:
		fmt.Fprintln(stderr, "outcome uncertain; inspect manually, do not retry")
		if err != nil {
			return 3
		}
		return 0
	case filereview.Refused(err):
		fmt.Fprintln(stderr, "file review refused; check the selected target and recorded decision")
		return 3
	case err != nil:
		fmt.Fprintln(stderr, "file review unavailable; check the selected scope and state")
		return 1
	default:
		return 0
	}
}

func bindFileReviewFlags(req *filereview.Request, target, token string, draft bool) bool {
	switch req.Action {
	case filereview.Preview, filereview.Status:
		_, err := policy.FrameID(req.RunID, filereview.Frame)
		return err == nil && token == "" && draft == (req.Action == filereview.Preview)
	case filereview.Approve, filereview.Reject, filereview.Apply:
		r, err := filereview.Decode(token)
		if err != nil || !draft || req.RunID != "" || r.Path != target {
			return false
		}
		req.Reference = &r
		return true
	default:
		return false
	}
}
