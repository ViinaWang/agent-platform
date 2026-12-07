package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/sessionclient"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionmodel"
)

const launchFixtureEndpoint = "https://127.0.0.1:9/v1/chat/completions"

func TestLocalProviderLaunchRequiresOneExactConfigurationAndDoesNotReadEnvironment(t *testing.T) {
	const text = "PRETEND_PRIVATE_VALUE"
	root := filepath.Join(t.TempDir(), "private state")
	base := []string{"-state=" + root, "-session-id=fixture-id", "-endpoint=" + launchFixtureEndpoint, "-model=fixture"}
	calls := 0
	lookup := func(string) (string, bool) {
		calls++
		return text, true
	}
	got, err := parseLocalSessionProviderLaunch(base, lookup)
	if err != nil || got.host == nil || got.sessionID != "fixture-id" ||
		got.route.Endpoint != launchFixtureEndpoint || got.route.Model != "fixture" || got.route.MaxCompletionTokens != 1024 {
		t.Fatalf("explicit configuration not preserved: %v", err)
	}
	for _, extra := range [][]string{
		{"-endpoint=https://127.0.0.1:8/v1/chat/completions"}, {"-token-env="},
		{"-token-env=bad-name"}, {"-token=" + text}, {"unexpected-project.json"},
		{"-insecure"}, {"-model"}, {"-max-completion-tokens=2049"},
	} {
		if _, err := parseLocalSessionProviderLaunch(append(append([]string{}, base...), extra...), lookup); !errors.Is(err, errSessionProviderLaunch) ||
			strings.Contains(err.Error(), text) {
			t.Fatalf("invalid startup flags exposed data or were accepted: %v", err)
		}
	}
	copied := append([]string{}, base...)
	copied[2] = "-endpoint=http://127.0.0.1:9/v1/chat/completions"
	if _, err := parseLocalSessionProviderLaunch(copied, lookup); !errors.Is(err, errSessionProviderLaunch) {
		t.Fatalf("insecure origin accepted: %v", err)
	}
	copied = append([]string{}, base...)
	copied[0] = "-state=."
	if _, err := parseLocalSessionProviderLaunch(copied, lookup); !errors.Is(err, errSessionProviderLaunch) {
		t.Fatalf("ambient directory accepted: %v", err)
	}
	if calls != 0 {
		t.Fatal("startup read an environment value")
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("startup touched the selected directory")
	}
}

func TestNamedCredentialLookupRunsOnlyAfterMatchingSendAndCannotBeReusedAtAnotherRoute(t *testing.T) {
	root := filepath.Join(t.TempDir(), "private state")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	client, err := sessionclient.Select(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	session, err := client.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const name = "PA_DESKTOP_FAKE_MISSING_BEARER_834C"
	var reads []string
	lookup := func(key string) (string, bool) {
		reads = append(reads, key)
		// An explicitly missing fake token guarantees no network request
		// even in the authorized lookup case.
		return "", false
	}
	cfg, err := parseLocalSessionProviderLaunch([]string{"-state", root, "-session-id", string(session.ID),
		"-endpoint", launchFixtureEndpoint, "-model", "fixture", "-token-env", name}, lookup)
	if err != nil {
		t.Fatal(err)
	}
	plan := sessionmodel.Plan{SessionID: cfg.sessionID, Expected: session.Revision,
		History: sessionmodel.HistoryRange{NoHistory: true}, UserText: "exact local fixture 仓颉",
		Target: sessionmodel.Target{Endpoint: cfg.route.Endpoint, Model: cfg.route.Model, MaxCompletionTokens: cfg.route.MaxCompletionTokens}}
	preview, err := cfg.host.Prepare(ctx, plan)
	if err != nil || len(reads) != 0 {
		t.Fatalf("preparing input touched credentials: %v", err)
	}
	if _, err := cfg.host.Send(ctx, preview, sessionmodel.Consent{AllowSend: true, Seal: "not this preview"}, nil); !errors.Is(err, sessionmodel.ErrConsent) ||
		len(reads) != 0 {
		t.Fatalf("wrong preview touched credentials: %v", err)
	}
	different := plan
	different.Target.Endpoint = "https://127.0.0.1:8/v1/chat/completions"
	otherPreview, err := cfg.host.Prepare(ctx, different)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.host.Send(ctx, otherPreview, sessionmodel.Consent{AllowSend: true, Seal: otherPreview.View().Seal}, nil); !errors.Is(err, sessionmodel.ErrCredential) ||
		len(reads) != 0 {
		t.Fatalf("different target read the pinned credential: %v", err)
	}
	if _, err := cfg.host.Send(ctx, preview, sessionmodel.Consent{AllowSend: true, Seal: preview.View().Seal}, nil); !errors.Is(err, sessionmodel.ErrCredential) ||
		len(reads) != 1 || reads[0] != name || strings.Contains(err.Error(), name) {
		t.Fatalf("matching send did not use exactly the selected name: %v", err)
	}
}
