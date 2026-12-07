package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/provider/openaichat"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionclient"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionmodel"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionstore"
)

func sessionProviderCommand(ctx context.Context, args []string, stdin io.Reader, out, stderr io.Writer, lookup func(string) (string, bool)) int {
	flags := flag.NewFlagSet("pa sessions provider", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	state := flags.String("state", "", "trusted absolute private local session directory")
	id := flags.String("session-id", "", "opaque saved session ID")
	expected := flags.Uint64("expected-revision", 0, "exact current revision; required even at 0")
	first := flags.Uint64("first", 0, "first included saved revision (inclusive)")
	last := flags.Uint64("last", 0, "last included saved revision (inclusive)")
	empty := flags.Bool("no-history", false, "explicitly include no saved messages")
	endpoint := flags.String("endpoint", "", "exact trusted HTTPS /v1/chat/completions endpoint")
	model := flags.String("model", "", "explicit model identifier")
	limit := flags.Int("max-completion-tokens", 1024, "request at most 1–2048 completion tokens")
	tokenEnv := flags.String("token-env", "", "optional bearer-token environment variable name")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(stderr)
			fmt.Fprintln(stderr, "pa sessions provider: one explicit text-only send to the selected endpoint")
			fmt.Fprintln(stderr, "Enter one JSON string with the message, then review the complete preview. Only its exact send line and the separate commit line authorize actions.")
			flags.PrintDefaults()
			return 0
		}
		fmt.Fprintln(stderr, "invalid provider session flags; use -help")
		return 2
	}
	seen := make(map[string]bool)
	flags.Visit(func(g *flag.Flag) { seen[g.Name] = true })
	if flags.NArg() != 0 || *id == "" || !seen["expected-revision"] ||
		(*empty && (seen["first"] || seen["last"])) || (!*empty && (!seen["first"] || !seen["last"])) ||
		(*tokenEnv != "" && !validEnvName(*tokenEnv)) {
		fmt.Fprintln(stderr, "select one saved session, exact revision, explicit history range or -no-history, and a valid route")
		return 2
	}
	if err := openaichat.ValidateConversationSelection(*endpoint, *model, *limit); err != nil {
		fmt.Fprintln(stderr, "invalid trusted provider endpoint, model, or token limit")
		return 2
	}
	client, err := sessionclient.Select(*state)
	if err != nil {
		fmt.Fprintln(stderr, "select the trusted absolute private session directory")
		return 2
	}
	var credential sessionmodel.Credential
	if *tokenEnv != "" {
		credential = func(ctx context.Context, _ sessionmodel.Target) (string, error) {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			token, found := lookup(*tokenEnv)
			if !found || token == "" {
				return "", sessionmodel.ErrCredential
			}
			return token, nil
		}
	}
	host := sessionmodel.New(client, credential)
	plan := sessionmodel.Plan{
		SessionID: contracts.SessionID(*id), Expected: contracts.Revision(*expected),
		History: sessionmodel.HistoryRange{First: contracts.Revision(*first), Last: contracts.Revision(*last), NoHistory: *empty},
		Target: sessionmodel.Target{Endpoint: *endpoint, Model: *model, MaxCompletionTokens: *limit},
	}
	fmt.Fprintln(stderr, "Enter a JSON string on one line. Review the complete preview before entering its exact send confirmation.")
	err = host.Dialogue(ctx, plan, stdin, out)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, sessionstore.ErrCommitUnknown), errors.Is(err, sessionmodel.ErrCommitReport):
		fmt.Fprintln(stderr, "commit result unconfirmed; inspect the displayed operation ID with pa sessions -action=lookup; do not resend")
		return 4
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		fmt.Fprintln(stderr, "provider session interrupted; no automatic retry or resume")
		return 130
	case errors.Is(err, sessionmodel.ErrDialogue), errors.Is(err, sessionmodel.ErrConsent), errors.Is(err, sessionmodel.ErrCommit):
		fmt.Fprintln(stderr, "confirmation absent or invalid; no further action attempted")
		return 2
	case errors.Is(err, sessionmodel.ErrPlan):
		fmt.Fprintln(stderr, "invalid or over-limit session preview")
		return 2
	case errors.Is(err, sessionmodel.ErrStale), errors.Is(err, sessionmodel.ErrUsed):
		fmt.Fprintln(stderr, "session changed or confirmation already used; no automatic retry")
		return 3
	case errors.Is(err, sessionmodel.ErrCredential):
		fmt.Fprintln(stderr, "selected provider credential unavailable")
		return 1
	default:
		fmt.Fprintln(stderr, "provider session unavailable or response not completed; no automatic retry")
		return 1
	}
}
