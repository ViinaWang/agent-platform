package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/sessionmodel"
)

func expectSetupField(t *testing.T, err error, field SetupField, inputs ...string) {
	t.Helper()
	var got SetupError
	if !errors.Is(err, ErrSetup) || !errors.As(err, &got) || got.Field != field {
		t.Fatalf("expected setup field %d, got %v", field, err)
	}
	for _, input := range inputs {
		if input != "" && strings.Contains(err.Error(), input) {
			t.Fatal("setup diagnostic echoed rejected input")
		}
	}
}

func TestHomeSetupRequiresExplicitActionAndDoesNotOpenFolders(t *testing.T) {
	parent := t.TempDir()
	state := filepath.Join(parent, "state #资料")
	workspace := filepath.Join(parent, "workspace #资料")
	if got, err := ValidateSession(SessionSetup{StateDir: state}); got != (SessionSetup{}) || err == nil {
		t.Fatal("defaulted to a local state action")
	} else {
		expectSetupField(t, err, SessionIntentField, state)
	}
	for _, intent := range []SessionIntent{OpenExisting, InitializeEmpty} {
		in := SessionSetup{StateDir: state, Intent: intent}
		// A not-yet-created folder is lexically valid. Only the separately
		// invoked local adapter may check existence/private/empty state.
		if got, err := ValidateSession(in); err != nil || got != in {
			t.Fatalf("lost exact requested action or folder: %v", err)
		}
	}
	in := WorkspaceSetup{Root: workspace}
	if got, err := ValidateWorkspace(in); err != nil || got != in {
		t.Fatalf("lost exact requested workspace folder: %v", err)
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatalf("validation touched either local folder: %v %v", entries, err)
	}
}

func TestHomeSetupDeniesInvalidFoldersWithoutEcho(t *testing.T) {
	absolute := t.TempDir()
	root := absolute
	for filepath.Dir(root) != root {
		root = filepath.Dir(root)
	}
	for _, path := range []string{"", "relative-private-fixture", ".", root, "//synthetic/network",
		absolute + "\x00suffix", absolute + "\u202Efixture", absolute + "\xff", absolute + strings.Repeat("x", 4097),
	} {
		if got, err := ValidateSession(SessionSetup{StateDir: path, Intent: OpenExisting}); got != (SessionSetup{}) || err == nil {
			t.Fatal("invalid session folder was accepted")
		} else {
			// Normal punctuation may occur in both generic labels and an OS
			// path; only longer raw inputs are useful redaction probes.
			if len(path) > 8 {
				expectSetupField(t, err, SessionFolderField, path)
			} else {
				expectSetupField(t, err, SessionFolderField)
			}
		}
		if got, err := ValidateWorkspace(WorkspaceSetup{Root: path}); got != (WorkspaceSetup{}) || err == nil {
			t.Fatal("invalid workspace folder was accepted")
		} else {
			expectSetupField(t, err, WorkspaceFolderField)
		}
	}
}

func TestHomeProviderRequiresExplicitExactRouteAndNameOnly(t *testing.T) {
	const endpoint = "https://provider-selection.invalid/v1/chat/completions"
	// No lookup callback/environment data is involved. Existence of this
	// named variable is irrelevant to validation, as is network resolution.
	explicit := ProviderSetup{
		Target: sessionmodel.Target{Endpoint: endpoint, Model: "Synthetic-Model", MaxCompletionTokens: 1024},
		TokenEnv: "PA_HOME_EXPLICIT_NAME_1",
	}
	if got, err := ValidateProvider(explicit); err != nil || got != explicit {
		t.Fatalf("exact route selection: %v", err)
	}
	noToken := explicit
	noToken.TokenEnv = ""
	if got, err := ValidateProvider(noToken); err != nil || got != noToken {
		t.Fatalf("optional credential-name selection: %v", err)
	}
	for _, target := range []sessionmodel.Target{
		{},
		{Endpoint: "http://provider-selection.invalid/v1/chat/completions", Model: "model", MaxCompletionTokens: 1024},
		{Endpoint: "https://sample-user:synthetic-private@provider-selection.invalid/v1/chat/completions", Model: "model", MaxCompletionTokens: 1024},
		{Endpoint: endpoint + "?query=synthetic-private", Model: "model", MaxCompletionTokens: 1024},
		{Endpoint: endpoint + "#synthetic-private", Model: "model", MaxCompletionTokens: 1024},
		{Endpoint: endpoint, Model: "sensitive-model\u202e-display", MaxCompletionTokens: 1024},
		{Endpoint: endpoint, Model: "", MaxCompletionTokens: 1024},
		{Endpoint: endpoint, Model: "model", MaxCompletionTokens: 2049},
	} {
		got, err := ValidateProvider(ProviderSetup{Target: target})
		if got != (ProviderSetup{}) || err == nil {
			t.Fatal("invalid provider route was accepted")
		}
		expectSetupField(t, err, ProviderRouteField, "synthetic-private", endpoint, "sensitive-model")
	}
	for _, name := range []string{"TOKEN-NAME-SYNTHETIC", "9INVALID_VARIABLE", "PA_FAKE_PLACEHOLDER=private-fixture", strings.Repeat("N", 129)} {
		in := explicit
		in.TokenEnv = name
		got, err := ValidateProvider(in)
		if got != (ProviderSetup{}) || err == nil {
			t.Fatal("invalid variable-name selection admitted")
		}
		expectSetupField(t, err, TokenEnvField, name, endpoint)
	}
}
