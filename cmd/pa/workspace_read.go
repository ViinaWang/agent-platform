package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/scopedread"
	"github.com/ViinaWang/agent-platform/internal/pa/workbench"
)

func workspaceCommand(ctx context.Context, args []string, out, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "list" && args[0] != "read" && args[0] != "search") {
		fmt.Fprintln(stderr, "usage: pa workspace {list|read|search} -root=ABS -path=REL; add -help to the action for flags")
		if len(args) == 1 && (args[0] == "-h" || args[0] == "-help" || args[0] == "--help") {
			return 0
		}
		return 2
	}
	action := args[0]
	flags := flag.NewFlagSet("pa workspace "+action, flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parser errors can contain paths/query values.
	root := flags.String("root", "", "explicit absolute local workspace root")
	path := flags.String("path", "", "explicit slash-relative path; use . for the opened root with list/search")
	var list contracts.ListRequest
	var read contracts.ReadRequest
	var search contracts.SearchRequest
	switch action {
	case "list":
		flags.IntVar(&list.MaxEntries, "max-entries", 0, "entry limit, 1 to 128 (default 64)")
	case "read":
		flags.IntVar(&read.StartLine, "start-line", 0, "first line, 1-based (default 1)")
		flags.IntVar(&read.MaxLines, "max-lines", 0, "line limit, 1 to 256 (default 64)")
		flags.IntVar(&read.MaxBytes, "max-bytes", 0, "complete-line output bytes, 1 to 32768 (default 32768)")
	case "search":
		flags.StringVar(&search.Query, "query", "", "nonempty case-sensitive literal, up to 256 UTF-8 bytes")
		flags.IntVar(&search.MaxHits, "max-hits", 0, "hit limit, 1 to 128 (default 32)")
		flags.IntVar(&search.MaxBytes, "max-bytes", 0, "complete-line output bytes, 1 to 32768 (default 32768)")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(stderr)
			fmt.Fprintf(stderr, "pa workspace %s: explicit local read-only action\n", action)
			flags.PrintDefaults()
			return 0
		}
		fmt.Fprintln(stderr, "invalid workspace action flags; see -help")
		return 2
	}
	if flags.NArg() != 0 || *root == "" || *path == "" || (action == "search" && search.Query == "") {
		fmt.Fprintln(stderr, "select an explicit root and path, and supply a literal query for search")
		return 2
	}

	reader, err := workbench.Open(ctx, *root)
	if err != nil {
		return workspaceCommandError(ctx, err, stderr)
	}
	var result any
	switch action {
	case "list":
		list.Path = *path
		result, err = reader.List(ctx, list)
	case "read":
		read.Path = *path
		result, err = reader.Read(ctx, read)
	case "search":
		search.Path = *path
		result, err = reader.Search(ctx, search)
	}
	closeErr := reader.Close()
	if err := errors.Join(err, closeErr); err != nil {
		return workspaceCommandError(ctx, err, stderr)
	}
	if err := ctx.Err(); err != nil {
		return workspaceCommandError(ctx, err, stderr)
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		fmt.Fprintln(stderr, "could not deliver workspace result")
		return 1
	}
	return 0
}

func workspaceCommandError(ctx context.Context, err error, stderr io.Writer) int {
	switch {
	case ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		fmt.Fprintln(stderr, "workspace action interrupted or its time limit reached")
		return 130
	case errors.Is(err, scopedread.ErrRequest):
		fmt.Fprintln(stderr, "invalid bounded workspace request")
		return 2
	case errors.Is(err, scopedread.ErrScope), errors.Is(err, scopedread.ErrLimit),
		errors.Is(err, scopedread.ErrText), errors.Is(err, scopedread.ErrChanged):
		fmt.Fprintln(stderr, "workspace request refused by local scope, text, or stability limits")
		return 3
	default:
		fmt.Fprintln(stderr, "workspace action failed")
		return 1
	}
}
