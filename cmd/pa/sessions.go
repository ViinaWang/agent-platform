package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionclient"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionstore"
)

func runSessionsCommand(ctx context.Context, args []string, out, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "provider" {
		return sessionProviderCommand(ctx, args[1:], os.Stdin, out, stderr, os.LookupEnv)
	}
	return sessionsCommand(ctx, args, os.Stdin, out, stderr)
}

func sessionsCommand(ctx context.Context, args []string, stdin io.Reader, out, stderr io.Writer) int {
	flags := flag.NewFlagSet("pa sessions", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	action := flags.String("action", "", "init, create, list, read, operation-id, lookup, or commit-mock")
	state := flags.String("state", "", "existing private absolute local session directory")
	id := flags.String("session-id", "", "opaque session ID")
	cursor := flags.String("cursor", "", "opaque list cursor")
	after := flags.Uint64("after-revision", 0, "read committed turns after this revision")
	expected := flags.Uint64("expected-revision", 0, "exact expected revision before append; required even at 0")
	page := flags.Int("limit", 8, "page size (1 to 32)")
	op := flags.String("operation-id", "", "host-selected operation identity for commit or lookup")
	mock := flags.Bool("use-mock", false, "explicitly commit the fixed local mock response (no model)")
	stdinOK := flags.Bool("message-stdin", false, "read bounded user text from stdin")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(stderr)
			fmt.Fprintln(stderr, "pa sessions: explicitly committed local conversation turns")
			fmt.Fprintln(stderr, "For a separately confirmed text send: pa sessions provider -help")
			flags.PrintDefaults()
			return 0
		}
		fmt.Fprintln(stderr, "invalid session flags; read -help")
		return 2
	}
	allowed := map[string][]string{
		"init": {"state"}, "create": {"state"}, "operation-id": {},
		"list": {"state", "cursor", "limit"},
		"read": {"state", "session-id", "after-revision", "limit"},
		"lookup": {"state", "session-id", "operation-id"},
		"commit-mock": {"state", "session-id", "expected-revision", "operation-id", "use-mock", "message-stdin"},
	}
	spec, ok := allowed[*action]
	seen := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { seen[f.Name] = true })
	if !ok || flags.NArg() != 0 || !onlySessionFlags(seen, spec) {
		fmt.Fprintln(stderr, "select one session action and only its documented flags")
		return 2
	}
	var payload any
	var err error
	if *action == "operation-id" {
		payload = struct{ OperationID contracts.OperationID `json:"operation_id"` }{sessionclient.NewOperationID()}
	} else {
		c, selectErr := sessionclient.Select(*state)
		if selectErr != nil {
			fmt.Fprintln(stderr, "select a private absolute local state directory")
			return 2
		}
		sid, oid := contracts.SessionID(*id), contracts.OperationID(*op)
		switch *action {
		case "init":
			err = c.Initialize(ctx)
			payload = struct{ Initialized bool `json:"initialized"` }{true}
		case "create":
			payload, err = c.Create(ctx)
		case "list":
			payload, err = c.List(ctx, contracts.SessionID(*cursor), *page)
		case "read":
			payload, err = c.Read(ctx, sid, contracts.Revision(*after), *page)
		case "lookup":
			payload, err = c.Lookup(ctx, sid, oid)
		case "commit-mock":
			if !*mock || !*stdinOK || !seen["expected-revision"] || sid == "" || oid == "" {
				fmt.Fprintln(stderr, "mock commit requires -use-mock, -message-stdin, session ID, operation ID, and explicit expected revision")
				return 2
			}
			var user string
			user, err = readSessionInput(ctx, stdin)
			if err == nil {
				payload, err = c.CommitMock(ctx, sid, contracts.Revision(*expected), oid, user, true)
			}
		}
	}
	if err != nil {
		// No raw paths, DB diagnostics, user prompts, or receipt contents on
		// stderr. An ambiguous commit is never automatically retried.
		switch {
		case errors.Is(err, sessionstore.ErrCommitUnknown):
			fmt.Fprintln(stderr, "commit unconfirmed; inspect with lookup or list before retrying")
			return 4
		case ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
			fmt.Fprintln(stderr, "session action interrupted; inspect saved state before retrying")
			return 130
		case errors.Is(err, sessionstore.ErrInvalid), errors.Is(err, sessionclient.ErrOptIn):
			fmt.Fprintln(stderr, "invalid bounded session request")
			return 2
		case errors.Is(err, sessionstore.ErrConflict), errors.Is(err, sessionstore.ErrLimit), errors.Is(err, sessionstore.ErrNotFound):
			fmt.Fprintln(stderr, "session request refused: not found, revision conflict, or limit reached")
			return 3
		default:
			if *action == "init" {
				fmt.Fprintln(stderr, "initialization unavailable; inspect existing state or deliberately select a fresh empty private directory")
			} else {
				fmt.Fprintln(stderr, "private session state unavailable; no automatic recovery was attempted")
			}
			return 1
		}
	}
	if err := json.NewEncoder(out).Encode(payload); err != nil {
		fmt.Fprintln(stderr, "could not deliver session result; inspect saved state before retrying")
		return 1
	}
	return 0
}

func onlySessionFlags(seen map[string]bool, allowed []string) bool {
	permit := map[string]bool{"action": true}
	for _, s := range allowed {
		permit[s] = true
	}
	for name := range seen {
		if !permit[name] {
			return false
		}
	}
	return true
}

func readSessionInput(ctx context.Context, in io.Reader) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c, ok := in.(io.Closer); ok {
		stop := context.AfterFunc(ctx, func() { _ = c.Close() })
		defer stop()
	}
	b, err := io.ReadAll(io.LimitReader(in, sessionclient.MaxTextBytes+1))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", err
	}
	if len(b) == 0 || len(b) > sessionclient.MaxTextBytes {
		return "", sessionstore.ErrInvalid
	}
	return string(b), nil
}
