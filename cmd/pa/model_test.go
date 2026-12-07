package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/provider/openaichat"
	"github.com/ViinaWang/agent-platform/internal/pa/run"
)

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

func TestModelCLIIsDisabledAndRejectsUnsafeArgumentsBeforeInput(t *testing.T) {
	tests := [][]string{
		{},
		{"-endpoint=https://adapter.invalid/v1/chat/completions", "-model=demo"},
		{"-allow-send", "-endpoint=http://adapter.invalid/v1/chat/completions", "-model=demo"},
		{"-allow-send", "-max-completion-tokens=fixture-diagnostic-secret"},
		{"-allow-send", "-endpoint=https://adapter.invalid/v1/chat/completions?fixture-diagnostic-secret", "-model=demo"},
		{"-allow-send", "-endpoint=https://adapter.invalid/v1/chat/completions", "-model=demo", "-token-env=bad variable"},
	}
	for _, args := range tests {
		var stdout, stderr bytes.Buffer
		got := modelCommand(t.Context(), args, readFunc(func([]byte) (int, error) {
			t.Fatal("unapproved input read")
			return 0, io.EOF
		}), &stdout, &stderr, func(string) (string, bool) {
			t.Fatal("unapproved credential lookup")
			return "", false
		}, func(openaichat.Config) (run.Provider, error) {
			t.Fatal("unapproved adapter construction")
			return nil, nil
		})
		if got != 2 || stdout.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), "fixture-diagnostic-secret") {
			t.Fatal("unsafe or sensitive usage diagnostic")
		}
	}
}

func TestModelCLIUsesOnlyExplicitPromptAndCredential(t *testing.T) {
	var stdout, stderr bytes.Buffer
	var requested []string
	got := modelCommand(t.Context(), []string{
		"-allow-send", "-endpoint=https://adapter.invalid/v1/chat/completions", "-model=fixture", "-token-env=ONLY_NAMED_TOKEN",
	}, strings.NewReader("explicit text\n"), &stdout, &stderr, func(name string) (string, bool) {
		requested = append(requested, name)
		return "synthetic-credential", true
	}, func(c openaichat.Config) (run.Provider, error) {
		if c.Prompt != "explicit text\n" || c.Token != "synthetic-credential" || c.Model != "fixture" ||
			c.Endpoint != "https://adapter.invalid/v1/chat/completions" || c.MaxCompletionTokens != 1024 {
			t.Fatal("unexpected fake adapter configuration")
		}
		return run.ScriptedProvider{Fragments: []string{
			"{\"seq\":1,\"type\":\"delta\",\"text\":\"safe output\"}\n",
			"{\"seq\":2,\"type\":\"stop\"}\n",
		}}, nil
	})
	if got != 0 || stderr.Len() != 0 || len(requested) != 1 || requested[0] != "ONLY_NAMED_TOKEN" ||
		!strings.Contains(stdout.String(), "run.completed") || strings.Contains(stdout.String(), "synthetic-credential") {
		t.Fatal("wrong provider command routing")
	}
}

type rejectedModelProvider struct{}

func (rejectedModelProvider) Open(context.Context) (io.ReadCloser, error) {
	return nil, fmt.Errorf("%w: fixture-diagnostic-secret", openaichat.ErrRemote)
}

func TestModelCLICompressesProviderErrorsAndBoundsPrompt(t *testing.T) {
	args := []string{"-allow-send", "-endpoint=https://adapter.invalid/v1/chat/completions", "-model=fixture"}
	for _, oversized := range []bool{false, true} {
		prompt := "fixture input"
		want := 1
		if oversized {
			prompt = strings.Repeat("x", openaichat.MaxPromptBytes+1)
			want = 2
		}
		var stdout, stderr bytes.Buffer
		code := modelCommand(t.Context(), args, strings.NewReader(prompt), &stdout, &stderr,
			func(string) (string, bool) { t.Fatal("implicit credential access"); return "", false },
			func(openaichat.Config) (run.Provider, error) {
				if oversized {
					t.Fatal("oversized prompt was passed to a provider")
				}
				return rejectedModelProvider{}, nil
			})
		if code != want || strings.Contains(stdout.String()+stderr.String(), "fixture-diagnostic-secret") ||
			(!oversized && !strings.Contains(stdout.String(), "run.failed")) {
			t.Fatal("unexpected failure status or sensitive diagnostics")
		}
	}
}
