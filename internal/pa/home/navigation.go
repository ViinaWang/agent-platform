// Package home owns the offline Desktop navigation and concurrency contract.
// It does not open files, state, credentials or network connections, and its
// leases do not authorize any provider send, approval, commit or Apply.
package home

import (
	"context"
	"errors"
	"sync"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
)

// Version is the local in-memory navigation contract, not a persisted format.
const Version = 1

type Route uint8

const (
	Home Route = iota
	Sessions
	Workspace
	Provider
	Reviews
)

type ReviewMode uint8

const (
	NoReview ReviewMode = iota
	StatusOnly
	LinkedReview
)

type Access uint8

const (
	Idle Access = iota
	Read
	Send
	Write
)

type Generation uint64

type SessionRef struct {
	ID       contracts.SessionID
	Revision contracts.Revision
}

type Snapshot struct {
	Version        int
	Route          Route
	Generation     Generation
	SessionScope   bool
	WorkspaceScope bool
	Session        SessionRef
	Review         ReviewMode
	Dirty          bool
	Active         Access
	Cancelling     bool
	Closed         bool
}

var (
	ErrClosed  = errors.New("the app window is closed")
	ErrExpired = errors.New("the screen or operation is no longer current")
	ErrBusy    = errors.New("wait for the active action to finish")
	ErrDiscard = errors.New("discard the unsaved draft before changing scope")
	ErrScope   = errors.New("select the required trusted local scope first")
)

const (
	CancelSendNotice   = "Cancellation cannot retract a request already sent. No automatic retry was attempted."
	UnconfirmedWrite   = "The write result is unconfirmed. Check the recorded status or operation ID. Do not retry."
	UnconfirmedSend    = "The send result is unconfirmed. Check before sending again. No automatic retry was attempted."
)

// Navigator has a valid zero value at the offline Home. It only keeps inert
// route metadata. Paths, text, endpoint and credentials stay out of this type.
type Navigator struct {
	mu             sync.Mutex
	route          Route
	generation     Generation
	sessionScope   bool
	workspaceScope bool
	session        SessionRef
	review         ReviewMode
	dirty, closed  bool
	active         *operation
}

func (n *Navigator) Snapshot() Snapshot {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.snapshot()
}

func (n *Navigator) snapshot() Snapshot {
	s := Snapshot{Version: Version, Route: n.route, Generation: n.generation,
		SessionScope: n.sessionScope, WorkspaceScope: n.workspaceScope, Session: n.session,
		Review: n.review, Dirty: n.dirty, Closed: n.closed}
	if n.active != nil {
		s.Active, s.Cancelling = n.active.kind, n.active.cancelling
	}
	return s
}

func (n *Navigator) current(at Generation) error {
	switch {
	case n.closed:
		return ErrClosed
	case at != n.generation:
		return ErrExpired
	case n.active != nil:
		return ErrBusy
	}
	return nil
}

func (n *Navigator) canDiscard(discard bool) error {
	if n.dirty && !discard {
		return ErrDiscard
	}
	return nil
}

func (n *Navigator) clear() {
	n.sessionScope, n.workspaceScope = false, false
	n.session, n.review = SessionRef{}, NoReview
	n.dirty = false
}

// Navigate changes only local routing. Reviews entered from ordinary
// navigation are always status-only. Provider can only be opened from one
// already selected session. Moving Home drops every capability generation.
func (n *Navigator) Navigate(at Generation, to Route, discard bool) (Snapshot, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.current(at); err != nil {
		return n.snapshot(), err
	}
	if to > Reviews {
		return n.snapshot(), ErrScope
	}
	if to == n.route && !(to == Reviews && n.review == LinkedReview) {
		return n.snapshot(), nil
	}
	if to == Provider && (n.route != Sessions || !n.sessionScope || n.session.ID == "") {
		return n.snapshot(), ErrScope
	}
	if err := n.canDiscard(discard); err != nil {
		return n.snapshot(), err
	}

	// A child can return to the exact parent scope, but its own drafts and
	// capabilities must be discarded. Other cross-screen moves clear scope.
	keepSession := (n.route == Sessions && to == Provider) ||
		(n.route == Provider && to == Sessions)
	keepWorkspace := n.route == Reviews && n.review == LinkedReview && to == Workspace
	savedSession, sessionScope, workspaceScope := n.session, n.sessionScope, n.workspaceScope
	n.clear()
	if keepSession {
		n.session, n.sessionScope = savedSession, sessionScope
	}
	if keepWorkspace {
		n.workspaceScope = workspaceScope
	}
	if to == Reviews {
		n.review = StatusOnly
	}
	n.route, n.generation = to, n.generation+1
	return n.snapshot(), nil
}

// ResetScope happens before a new explicit open or initialization. It
// invalidates all previous selection handles even if that new setup fails.
func (n *Navigator) ResetScope(at Generation, discard bool) (Snapshot, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.current(at); err != nil {
		return n.snapshot(), err
	}
	if n.route != Sessions && n.route != Workspace {
		return n.snapshot(), ErrScope
	}
	if err := n.canDiscard(discard); err != nil {
		return n.snapshot(), err
	}
	n.clear()
	n.generation++
	return n.snapshot(), nil
}

// BindSessions/BindWorkspace record that the UI host successfully opened
// the user's explicitly selected local scope. They do not perform the open.
func (n *Navigator) BindSessions(at Generation) (Snapshot, error) {
	return n.bindScope(at, Sessions)
}

func (n *Navigator) BindWorkspace(at Generation) (Snapshot, error) {
	return n.bindScope(at, Workspace)
}

func (n *Navigator) bindScope(at Generation, route Route) (Snapshot, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.current(at); err != nil {
		return n.snapshot(), err
	}
	if n.route != route || n.dirty || n.sessionScope || n.workspaceScope {
		return n.snapshot(), ErrScope
	}
	n.sessionScope, n.workspaceScope = route == Sessions, route == Workspace
	n.generation++
	return n.snapshot(), nil
}

func (n *Navigator) SelectSession(at Generation, ref SessionRef, discard bool) (Snapshot, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.current(at); err != nil {
		return n.snapshot(), err
	}
	if n.route != Sessions || !n.sessionScope || ref.ID == "" {
		return n.snapshot(), ErrScope
	}
	if n.session == ref {
		return n.snapshot(), nil
	}
	if err := n.canDiscard(discard); err != nil {
		return n.snapshot(), err
	}
	n.session, n.dirty, n.generation = ref, false, n.generation+1
	return n.snapshot(), nil
}

// OpenLinkedReview is a separate operator action from browsing. It retains
// only the active workspace generation boundary; the existing trusted
// review still validates the actual pin, evidence, target, draft and grants.
func (n *Navigator) OpenLinkedReview(at Generation, discard bool) (Snapshot, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.current(at); err != nil {
		return n.snapshot(), err
	}
	if n.route != Workspace || !n.workspaceScope {
		return n.snapshot(), ErrScope
	}
	if err := n.canDiscard(discard); err != nil {
		return n.snapshot(), err
	}
	n.route, n.review, n.dirty, n.generation = Reviews, LinkedReview, false, n.generation+1
	return n.snapshot(), nil
}

func (n *Navigator) SetDirty(at Generation, dirty bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.current(at); err != nil {
		return err
	}
	if dirty && (n.route == Home || (n.route == Reviews && n.review == StatusOnly)) {
		return ErrScope
	}
	n.dirty = dirty
	return nil
}

type operation struct {
	kind       Access
	ctx        context.Context
	stop       context.CancelFunc
	cancelling bool // protected by Navigator.mu
}

// Lease is an in-process async result gate, not a grant to access storage or
// a provider. A copied lease remains bound to the exact same operation.
type Lease struct {
	owner      *Navigator
	operation  *operation
	generation Generation
}

func (l Lease) Context() context.Context {
	if l.operation == nil {
		return nil
	}
	return l.operation.ctx
}

func (l Lease) Generation() Generation { return l.generation }

// Begin serializes recognized actions inside this window. It never starts
// work. In particular, a provider or file host must independently check
// actual user consent, preview and revision before any side effect.
func (n *Navigator) Begin(ctx context.Context, at Generation, kind Access) (Lease, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.current(at); err != nil {
		return Lease{}, err
	}
	if ctx == nil {
		return Lease{}, ErrScope
	}
	if err := ctx.Err(); err != nil {
		return Lease{}, err
	}
	switch kind {
	case Read:
		if n.route == Home {
			return Lease{}, ErrScope
		}
	case Send:
		if n.route != Provider || !n.sessionScope || n.session.ID == "" {
			return Lease{}, ErrScope
		}
	case Write:
		// Sessions can explicitly initialize a selected empty directory;
		// that is why an already open session scope isn't required here.
		if n.route != Sessions && n.route != Provider && !(n.route == Reviews && n.review == LinkedReview) {
			return Lease{}, ErrScope
		}
	default:
		return Lease{}, ErrScope
	}
	child, stop := context.WithCancel(ctx)
	n.active = &operation{kind: kind, ctx: child, stop: stop}
	return Lease{owner: n, operation: n.active, generation: n.generation}, nil
}

func (n *Navigator) matches(l Lease) bool {
	return !n.closed && l.owner == n && l.operation != nil && l.operation == n.active && l.generation == n.generation
}

// Cancel requests cancellation of a read or send. The old generation stays
// busy until Finish acknowledges teardown. Writes have no cancel/retry UI
// from this gate; the trusted host must report the durable result.
func (n *Navigator) Cancel(l Lease) error {
	n.mu.Lock()
	if !n.matches(l) {
		n.mu.Unlock()
		return ErrExpired
	}
	if n.active.kind == Write {
		n.mu.Unlock()
		return ErrBusy
	}
	op := n.active
	op.cancelling = true
	n.mu.Unlock()
	op.stop()
	return nil
}

type FinishResult struct {
	Matched      bool   // this exact operation, not an old callback
	AcceptResult bool   // cancelled read/send results may not land in the view
	RecoveryText string // advisory; use the trusted receipt for reconciliation
}

// Finish releases only the matching lease. For an interrupted write the
// caller still receives the trusted write outcome and can reconcile it
// rather than assuming a cancellation rewound the effect.
func (n *Navigator) Finish(l Lease, uncertain bool) FinishResult {
	n.mu.Lock()
	if !n.matches(l) {
		n.mu.Unlock()
		return FinishResult{}
	}
	op := n.active
	cancelled := op.cancelling || op.ctx.Err() != nil
	n.active = nil
	n.mu.Unlock()
	op.stop()
	out := FinishResult{Matched: true, AcceptResult: !cancelled || op.kind == Write}
	switch {
	case op.kind == Write && (uncertain || cancelled):
		out.RecoveryText = UnconfirmedWrite
	case op.kind == Send && cancelled:
		out.RecoveryText = CancelSendNotice
	case op.kind == Send && uncertain:
		out.RecoveryText = UnconfirmedSend
	}
	return out
}

// Close discards all local navigation state and prevents late UI results.
// It asks any operation to stop; it cannot retract already-started effects.
func (n *Navigator) Close() {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return
	}
	n.closed = true
	op := n.active
	n.active = nil
	n.clear()
	n.route, n.generation = Home, n.generation+1
	n.mu.Unlock()
	if op != nil {
		op.stop()
	}
}
