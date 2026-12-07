package main

import (
	"errors"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ViinaWang/agent-platform/internal/pa/provider/openaichat"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionclient"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionmodel"
)

// Setup input validation is intentionally separate from explicit subsequent
// local operations and per-request provider consent.
type SessionIntent uint8

const (
	OpenExisting SessionIntent = iota + 1
	InitializeEmpty
)

type SessionSetup struct {
	StateDir string
	Intent   SessionIntent
}

type WorkspaceSetup struct{ Root string }

type ProviderSetup struct {
	Target   sessionmodel.Target
	TokenEnv string // Optional name only; never a credential value.
}

type SetupField uint8

const (
	SessionFolderField SetupField = iota + 1
	SessionIntentField
	WorkspaceFolderField
	ProviderRouteField
	TokenEnvField
)

var ErrSetup = errors.New("invalid setup selection")

// SetupError holds a fixed field identifier, not the rejected input or
// another diagnostic that might quote a path, credential or provider name.
type SetupError struct{ Field SetupField }

func (e SetupError) Unwrap() error { return ErrSetup }

func (e SetupError) Error() string {
	switch e.Field {
	case SessionFolderField:
		return "Session folder: enter an absolute local folder"
	case SessionIntentField:
		return "Session action: choose Open existing or Initialize empty"
	case WorkspaceFolderField:
		return "Workspace folder: enter an absolute local folder"
	case ProviderRouteField:
		return "Provider route: enter an exact HTTPS chat endpoint, model and valid completion limit"
	case TokenEnvField:
		return "Token environment variable: enter only a valid variable name, or leave it blank"
	default:
		return ErrSetup.Error()
	}
}

func ValidateSession(in SessionSetup) (SessionSetup, error) {
	if in.Intent != OpenExisting && in.Intent != InitializeEmpty {
		return SessionSetup{}, SetupError{Field: SessionIntentField}
	}
	if !validHomeFolder(in.StateDir) {
		return SessionSetup{}, SetupError{Field: SessionFolderField}
	}
	return in, nil
}

func ValidateWorkspace(in WorkspaceSetup) (WorkspaceSetup, error) {
	if !validHomeFolder(in.Root) {
		return WorkspaceSetup{}, SetupError{Field: WorkspaceFolderField}
	}
	return in, nil
}

func validHomeFolder(s string) bool {
	// Select performs only lexical validation; it does not open a store.
	if _, err := sessionclient.Select(s); err != nil || !utf8.ValidString(s) ||
		strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return false
	}
	// Do not offer an entire filesystem volume as a Home selection. Do
	// not canonicalize, inspect or substitute the caller's exact input.
	clean := filepath.Clean(s)
	return filepath.Dir(clean) != clean
}

// ValidateProvider is only for a separate, explicitly selected provider
// route. The zero value is not a default route, and no lookup is performed.
func ValidateProvider(in ProviderSetup) (ProviderSetup, error) {
	t := in.Target
	if err := openaichat.ValidateConversationSelection(t.Endpoint, t.Model, t.MaxCompletionTokens); err != nil {
		return ProviderSetup{}, SetupError{Field: ProviderRouteField}
	}
	if in.TokenEnv != "" && !validSessionProviderEnvName(in.TokenEnv) {
		return ProviderSetup{}, SetupError{Field: TokenEnvField}
	}
	return in, nil
}
