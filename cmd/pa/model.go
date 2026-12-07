package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ViinaWang/agent-platform/internal/contract"
	"github.com/ViinaWang/agent-platform/internal/pa/provider/openaichat"
	"github.com/ViinaWang/agent-platform/internal/pa/run"
)

func runModelCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return modelCommand(ctx, args, os.Stdin, stdout, stderr, os.LookupEnv,
		func(config openaichat.Config) (run.Provider, error) { return openaichat.New(config) })
}

func modelCommand(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer,
	lookup func(string) (string, bool), create func(openaichat.Config) (run.Provider, error),
) int {
	flags := flag.NewFlagSet("pa model", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	send := flags.Bool("allow-send", false, "explicitly send one stdin prompt to the selected HTTPS endpoint")
	endpoint := flags.String("endpoint", "", "exact trusted HTTPS /v1/chat/completions endpoint")
	model := flags.String("model", "", "explicit model identifier")
	tokenEnv := flags.String("token-env", "", "optional name of a bearer-token environment variable")
	limit := flags.Int("max-completion-tokens", 1024, "request up to this many completion tokens (1–2048)")
	// flag's default parse errors can echo arbitrary input. The subcommand
	// uses only a generic usage error for failed parses.
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(stderr)
			fmt.Fprintln(stderr, "pa model sends one explicit stdin prompt to a trusted HTTPS provider:")
			flags.PrintDefaults()
			return 0
		}
		fmt.Fprintln(stderr, "invalid provider flags; read -help for usage")
		return 2
	}
	if flags.NArg() != 0 || !*send {
		fmt.Fprintln(stderr, "provider disabled without explicit -allow-send; read -help for stdin usage")
		return 2
	}
	if err := openaichat.ValidateSelection(*endpoint, *model, *limit); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	token := ""
	if *tokenEnv != "" {
		if !validEnvName(*tokenEnv) {
			fmt.Fprintln(stderr, "select a valid token environment variable name")
			return 2
		}
		var found bool
		token, found = lookup(*tokenEnv)
		if !found || token == "" {
			fmt.Fprintln(stderr, "selected token environment variable is missing or empty")
			return 2
		}
	}
	if ctx.Err() != nil {
		return 130
	}
	if closer, ok := stdin.(io.Closer); ok {
		stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
		defer stop()
	}
	input, err := io.ReadAll(io.LimitReader(stdin, openaichat.MaxPromptBytes+1))
	if ctx.Err() != nil {
		return 130
	}
	if err != nil {
		fmt.Fprintln(stderr, "could not read the explicit stdin prompt")
		return 1
	}
	if len(input) == 0 || len(input) > openaichat.MaxPromptBytes || strings.TrimSpace(string(input)) == "" {
		fmt.Fprintln(stderr, "provide a nonempty, bounded UTF-8 prompt on stdin")
		return 2
	}
	provider, err := create(openaichat.Config{
		Endpoint: *endpoint, Model: *model, Prompt: string(input), Token: token, MaxCompletionTokens: *limit,
	})
	if err != nil {
		fmt.Fprintln(stderr, modelDiagnostic(err))
		if errors.Is(err, openaichat.ErrConfig) {
			return 2
		}
		return 1
	}
	enc := json.NewEncoder(stdout)
	_, err = run.ExecuteProvider(ctx, "pa-model", provider, nil, func(e contract.Event) error { return enc.Encode(e) })
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return 130
	}
	if err != nil {
		fmt.Fprintln(stderr, modelDiagnostic(err))
		return 1
	}
	return 0
}

func validEnvName(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	for i, c := range name {
		if !(c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func modelDiagnostic(err error) string {
	switch {
	case errors.Is(err, openaichat.ErrConfig):
		return "invalid provider configuration or stdin prompt"
	case errors.Is(err, openaichat.ErrRedirect):
		return "provider redirect refused"
	case errors.Is(err, openaichat.ErrRemote):
		return "provider reported an error"
	case errors.Is(err, openaichat.ErrTransport):
		return "provider connection or read failed"
	case errors.Is(err, openaichat.ErrProtocol):
		return "unsupported or invalid provider response"
	case errors.Is(err, openaichat.ErrIncomplete):
		return "provider response was incomplete"
	case errors.Is(err, openaichat.ErrLimit):
		return "provider response exceeded a limit"
	default:
		return "provider operation failed"
	}
}
