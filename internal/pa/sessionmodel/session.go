// Package sessionmodel implements an explicit, text-only provider session.
// It never executes tools, reads a workspace, or saves a preview or a secret.
package sessionmodel

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/ViinaWang/agent-platform/internal/contract"
	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/provider/openaichat"
	"github.com/ViinaWang/agent-platform/internal/pa/run"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionclient"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionstore"
)

const (
	MaxHistoryPairs = openaichat.MaxHistoryPairs
	MaxInputBytes   = openaichat.MaxConversationBytes
	MaxResponseBytes = sessionclient.MaxTextBytes
)

var (
	ErrPlan       = errors.New("invalid or over-limit provider session preview")
	ErrConsent    = errors.New("the exact provider preview requires explicit send confirmation")
	ErrCommit     = errors.New("the completed provider turn requires explicit local commit")
	ErrUsed       = errors.New("this provider session action was already attempted")
	ErrStale      = errors.New("the selected local session changed; preview again")
	ErrLocal      = errors.New("selected local session is unavailable")
	ErrCredential = errors.New("the selected provider credential is unavailable")
	ErrProvider   = errors.New("the provider did not complete a supported text response")
)

type Target struct {
	Endpoint, Model     string
	MaxCompletionTokens int
}

type HistoryRange struct {
	First, Last contracts.Revision // inclusive and 1-based
	NoHistory   bool               // explicit empty selection; First and Last must be zero
}

type Plan struct {
	SessionID contracts.SessionID
	Expected  contracts.Revision
	History   HistoryRange
	Target    Target
	UserText  string
}

type HistoryTurn struct {
	Revision                contracts.Revision
	UserText, AssistantText string
}

type PreviewView struct {
	Plan  Plan
	Turns []HistoryTurn
	Seal  string
}

type Consent struct {
	AllowSend bool
	Seal      string
}

type CompletionView struct {
	SessionID     contracts.SessionID
	Expected      contracts.Revision
	OperationID   contracts.OperationID // read-only reconciliation after uncertain commit
	AssistantText string
}

// Store is the trusted local session client. Its write is an existing atomic
// compare-and-append; it receives only one complete human/assistant pair.
type Store interface {
	Read(context.Context, contracts.SessionID, contracts.Revision, int) (contracts.TurnPage, error)
	CommitText(context.Context, contracts.SessionID, contracts.Revision, contracts.OperationID, string, string) (contracts.Turn, error)
}

// Credential is an optional trusted host hook. It runs only after consent and
// pre-send freshness checks. Tokens never enter a preview or stored turn.
type Credential func(context.Context, Target) (string, error)

type Host struct {
	store      Store
	credential Credential
	build      func(openaichat.ConversationConfig) (run.Provider, error)
}

func New(store Store, credential Credential) *Host {
	return &Host{store: store, credential: credential,
		build: func(c openaichat.ConversationConfig) (run.Provider, error) { return openaichat.NewConversation(c) }}
}

// A copied Preview or Completion still shares its one-shot state.
type Preview struct{ state *previewState }
type previewState struct {
	owner *Host
	view  PreviewView
	used  atomic.Bool
}

func (p Preview) View() PreviewView {
	if p.state == nil {
		return PreviewView{}
	}
	v := p.state.view
	v.Turns = slices.Clone(v.Turns)
	return v
}

type Completion struct{ state *completionState }
type completionState struct {
	owner   *Host
	preview *previewState
	view    CompletionView
	used    atomic.Bool
}

func (c Completion) View() CompletionView {
	if c.state == nil {
		return CompletionView{}
	}
	return c.state.view
}

func (h *Host) Prepare(ctx context.Context, p Plan) (Preview, error) {
	if h == nil || h.store == nil || h.build == nil {
		return Preview{}, ErrLocal
	}
	if err := openaichat.ValidateConversationSelection(p.Target.Endpoint, p.Target.Model, p.Target.MaxCompletionTokens); err != nil {
		return Preview{}, ErrPlan
	}
	if !openaichat.ValidConversationText(p.UserText) {
		return Preview{}, ErrPlan
	}
	v, err := h.snapshot(ctx, p)
	if err != nil {
		return Preview{}, err
	}
	v.Seal = rand.Text()
	return Preview{state: &previewState{owner: h, view: v}}, nil
}

func (h *Host) snapshot(ctx context.Context, p Plan) (PreviewView, error) {
	if err := ctx.Err(); err != nil {
		return PreviewView{}, err
	}
	if p.SessionID == "" || p.Expected >= sessionstore.MaxTurns {
		return PreviewView{}, ErrPlan
	}
	rangeSpec := p.History
	readAfter := p.Expected
	count := 0
	if rangeSpec.NoHistory {
		if rangeSpec.First != 0 || rangeSpec.Last != 0 {
			return PreviewView{}, ErrPlan
		}
	} else {
		if rangeSpec.First == 0 || rangeSpec.Last < rangeSpec.First || rangeSpec.Last > p.Expected ||
			rangeSpec.Last-rangeSpec.First+1 > MaxHistoryPairs {
			return PreviewView{}, ErrPlan
		}
		readAfter, count = rangeSpec.First-1, int(rangeSpec.Last-rangeSpec.First+1)
	}
	page, err := h.store.Read(ctx, p.SessionID, readAfter, max(1, count))
	if ctx.Err() != nil {
		return PreviewView{}, ctx.Err()
	}
	switch {
	case errors.Is(err, sessionstore.ErrNotFound), errors.Is(err, sessionstore.ErrConflict):
		return PreviewView{}, ErrStale
	case err != nil:
		return PreviewView{}, ErrLocal
	case page.Session.ID != p.SessionID, page.Session.Revision != p.Expected:
		return PreviewView{}, ErrStale
	case len(page.Turns) != count:
		return PreviewView{}, ErrLocal
	}
	if count > 0 {
		more := rangeSpec.Last < p.Expected
		if more != page.More || (more && page.Next != rangeSpec.Last) || (!more && page.Next != 0) {
			return PreviewView{}, ErrLocal
		}
	} else if page.More || page.Next != 0 {
		return PreviewView{}, ErrLocal
	}
	v := PreviewView{Plan: p, Turns: make([]HistoryTurn, 0, count)}
	left := MaxInputBytes - len(p.UserText)
	for i, row := range page.Turns {
		if row.SessionID != p.SessionID || row.Revision != readAfter+contracts.Revision(i)+1 {
			return PreviewView{}, ErrLocal
		}
		if !openaichat.ValidConversationText(row.UserText) || !openaichat.ValidConversationText(row.AssistantText) ||
			len(row.UserText) > left || len(row.AssistantText) > left-len(row.UserText) {
			return PreviewView{}, ErrPlan
		}
		left -= len(row.UserText) + len(row.AssistantText)
		// Deliberately omit receipt references and all operation metadata.
		v.Turns = append(v.Turns, HistoryTurn{row.Revision, row.UserText, row.AssistantText})
	}
	return v, nil
}

func (h *Host) current(ctx context.Context, expected PreviewView) error {
	actual, err := h.snapshot(ctx, expected.Plan)
	if err != nil {
		return err
	}
	if !slices.Equal(expected.Turns, actual.Turns) {
		return ErrStale
	}
	return nil
}

// Send consumes one consent for one provider attempt. A failed or canceled
// stream may have displayed partial text, but cannot create a Completion.
// No store write happens here, and no request or stream is retried.
func (h *Host) Send(ctx context.Context, p Preview, grant Consent, onDelta func(string) error) (Completion, error) {
	s := p.state
	if h == nil || s == nil || s.owner != h || !grant.AllowSend || grant.Seal == "" || grant.Seal != s.view.Seal {
		return Completion{}, ErrConsent
	}
	if !s.used.CompareAndSwap(false, true) {
		return Completion{}, ErrUsed
	}
	if err := h.current(ctx, s.view); err != nil {
		return Completion{}, err
	}
	t := s.view.Plan.Target
	token := ""
	if h.credential != nil {
		var err error
		token, err = h.credential(ctx, t)
		if ctx.Err() != nil {
			return Completion{}, ctx.Err()
		}
		if err != nil || token == "" {
			return Completion{}, ErrCredential
		}
	}
	// The credential lookup can take time. Reconfirm the same revision and
	// selected bytes just before constructing a network request.
	if err := h.current(ctx, s.view); err != nil {
		return Completion{}, err
	}
	history := make([]openaichat.HistoryPair, 0, len(s.view.Turns))
	for _, turn := range s.view.Turns {
		history = append(history, openaichat.HistoryPair{UserText: turn.UserText, AssistantText: turn.AssistantText})
	}
	stream, err := h.build(openaichat.ConversationConfig{
		Endpoint: t.Endpoint, Model: t.Model, Prompt: s.view.Plan.UserText, Token: token,
		MaxCompletionTokens: t.MaxCompletionTokens, History: history,
	})
	if err != nil {
		return Completion{}, safeProviderError(ctx, err)
	}

	var result strings.Builder
	status, err := run.ExecuteProvider(ctx, "explicit-session-text", stream, nil, func(ev contract.Event) error {
		if ev.Kind != contract.Delta {
			return nil
		}
		if !openaichat.SafeConversationFragment(ev.Text) {
			return openaichat.ErrProtocol
		}
		if len(ev.Text) > MaxResponseBytes-result.Len() {
			return openaichat.ErrLimit
		}
		result.WriteString(ev.Text)
		if onDelta != nil {
			if err := onDelta(ev.Text); err != nil {
				return ErrProvider
			}
		}
		return nil
	})
	if err != nil {
		return Completion{}, safeProviderError(ctx, err)
	}
	if status.Phase != run.Finished || !openaichat.ValidConversationText(result.String()) {
		return Completion{}, safeProviderError(ctx, ErrProvider)
	}
	if err := h.current(ctx, s.view); err != nil {
		return Completion{}, err
	}
	return Completion{state: &completionState{owner: h, preview: s, view: CompletionView{
		SessionID: s.view.Plan.SessionID, Expected: s.view.Plan.Expected,
		OperationID: sessionclient.NewOperationID(), AssistantText: result.String(),
	}}}, nil
}

func safeProviderError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, known := range []error{openaichat.ErrRedirect, openaichat.ErrProtocol, openaichat.ErrIncomplete,
		openaichat.ErrRemote, openaichat.ErrLimit, openaichat.ErrTransport, openaichat.ErrConfig} {
		if errors.Is(err, known) {
			return known
		}
	}
	return ErrProvider
}

// Commit never contacts the provider. An unconfirmed outcome stays uncertain:
// inspect the operation ID in the existing store instead of retrying.
func (h *Host) Commit(ctx context.Context, completed Completion, explicit bool) (contracts.Turn, error) {
	c := completed.state
	if h == nil || c == nil || c.owner != h || !explicit {
		return contracts.Turn{}, ErrCommit
	}
	if !c.used.CompareAndSwap(false, true) {
		return contracts.Turn{}, ErrUsed
	}
	if err := h.current(ctx, c.preview.view); err != nil {
		return contracts.Turn{}, err
	}
	v := c.view
	t, err := h.store.CommitText(ctx, v.SessionID, v.Expected, v.OperationID, c.preview.view.Plan.UserText, v.AssistantText)
	switch {
	case errors.Is(err, sessionstore.ErrCommitUnknown), err != nil && t.OperationID != "":
		return contracts.Turn{}, sessionstore.ErrCommitUnknown
	case errors.Is(err, sessionstore.ErrConflict), errors.Is(err, sessionstore.ErrNotFound):
		return contracts.Turn{}, ErrStale
	case err != nil && ctx.Err() != nil:
		return contracts.Turn{}, ctx.Err()
	case err != nil:
		return contracts.Turn{}, ErrLocal
	}
	if t.SessionID != v.SessionID || t.Revision != v.Expected+1 || t.OperationID != v.OperationID ||
		t.UserText != c.preview.view.Plan.UserText || t.AssistantText != v.AssistantText || t.ReviewReceiptRef != "" {
		return contracts.Turn{}, sessionstore.ErrCommitUnknown
	}
	return t, nil
}
