package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"strings"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sendreview"
	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/provider/openaichat"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionclient"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionmodel"
)

const localSessionProviderFlag = "--local-session-provider"

var errSessionProviderLaunch = errors.New("select an absolute private local session directory, one saved session ID, and an exact trusted HTTPS route")

type localSessionProviderLaunch struct {
	client    sessionclient.Client
	host      *sessionmodel.Host
	sessionID contracts.SessionID
	route     sendreview.Route
}

// parseLocalSessionProviderLaunch does not open the selected store, load a
// credential or contact the selected endpoint. Only the explicit mode may
// call it, and only a subsequent per-send consent can reach the named lookup.
func parseLocalSessionProviderLaunch(args []string, lookup func(string) (string, bool)) (localSessionProviderLaunch, error) {
	var invalid localSessionProviderLaunch
	seen, ok := exactProviderLaunchFlags(args)
	if !ok {
		return invalid, errSessionProviderLaunch
	}
	flags := flag.NewFlagSet(localSessionProviderFlag, flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Reject raw argument echo.
	state := flags.String("state", "", "selected private local session directory")
	id := flags.String("session-id", "", "one selected saved session ID")
	endpoint := flags.String("endpoint", "", "exact trusted HTTPS endpoint")
	model := flags.String("model", "", "explicit model ID")
	limit := flags.Int("max-completion-tokens", 1024, "bounded completion tokens")
	tokenEnv := flags.String("token-env", "", "optional explicit environment variable name")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || !validSessionLaunchID(*id) ||
		(seen["token-env"] && (!validSessionProviderEnvName(*tokenEnv) || lookup == nil)) {
		return invalid, errSessionProviderLaunch
	}
	if err := openaichat.ValidateConversationSelection(*endpoint, *model, *limit); err != nil {
		return invalid, errSessionProviderLaunch
	}
	client, err := sessionclient.Select(*state)
	if err != nil {
		return invalid, errSessionProviderLaunch
	}
	target := sessionmodel.Target{Endpoint: *endpoint, Model: *model, MaxCompletionTokens: *limit}
	var readCredential sessionmodel.Credential
	if seen["token-env"] {
		name := *tokenEnv
		readCredential = func(ctx context.Context, approved sessionmodel.Target) (string, error) {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			if approved != target {
				return "", sessionmodel.ErrCredential
			}
			token, ok := lookup(name)
			if !ok || token == "" {
				return "", sessionmodel.ErrCredential
			}
			return token, nil
		}
	}
	return localSessionProviderLaunch{
		client: client, host: sessionmodel.New(client, readCredential), sessionID: contracts.SessionID(*id),
		route: sendreview.Route{Endpoint: target.Endpoint, Model: target.Model, MaxCompletionTokens: target.MaxCompletionTokens},
	}, nil
}

// Reject unknown/duplicate options and positional arguments before flag's
// normal typed conversion. There is no shorthand that could select another
// route, raw credential field, development transport or config discovery.
func exactProviderLaunchFlags(args []string) (map[string]bool, bool) {
	seen := make(map[string]bool)
	for i := 0; i < len(args); i++ {
		key, _, hasValue := strings.Cut(args[i], "=")
		if !strings.HasPrefix(key, "-") {
			return nil, false
		}
		key = strings.TrimPrefix(strings.TrimPrefix(key, "-"), "-")
		switch key {
		case "state", "session-id", "endpoint", "model", "max-completion-tokens", "token-env":
		default:
			return nil, false
		}
		if seen[key] {
			return nil, false
		}
		seen[key] = true
		if !hasValue {
			i++
			if i == len(args) {
				return nil, false
			}
		}
	}
	return seen, seen["state"] && seen["session-id"] && seen["endpoint"] && seen["model"]
}

func validSessionLaunchID(id string) bool {
	return id != "" && len(id) <= 128 && !strings.ContainsFunc(id, func(ch rune) bool {
		return ch < 33 || ch > 126
	})
}

func validSessionProviderEnvName(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	for i, ch := range name {
		if !(ch == '_' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' ||
			i > 0 && ch >= '0' && ch <= '9') {
			return false
		}
	}
	return true
}
