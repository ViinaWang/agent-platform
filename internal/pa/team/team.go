// Package team coordinates a small, read-only synthetic review. It does not
// expose a spawn function, tool handle, shared context, or actual workspace
// to either worker.
package team

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Role string

const (
	Structure Role = "structure"
	Copy      Role = "copy"

	ParentID = "pa-review"
	maxCount = 2
	maxUnits = 2

	heading = "# Demo README"
	copyLine = "Reviewed mock update."
	Path = "README.md"
	Text = heading + "\n\n" + copyLine + "\n"
)

type State string

const (
	Completed State = "completed"
	Partial   State = "partial"
	Denied    State = "denied"
	Cancelled State = "cancelled"
	Failed    State = "failed"
)

var ErrScope = errors.New("host selection is outside the worker allowlist")
var ErrLimit = errors.New("host worker count or work budget would be exceeded")
var ErrFinding = errors.New("worker result does not match its assigned fixture")

// Permit is supplied by the host, never by a provider. One work unit is
// reserved per worker before admission. Units are not tokens or currency.
type Permit struct {
	Roles       []Role
	MaxChildren int
	WorkBudget  int
}

func ReviewPermit() Permit {
	return Permit{Roles: []Role{Structure, Copy}, MaxChildren: maxCount, WorkBudget: maxUnits}
}

type Node struct {
	ID       string `json:"id"`
	ParentID string `json:"parent_id,omitempty"`
	Role     Role   `json:"role,omitempty"`
	Depth    int    `json:"depth"`
	State    State  `json:"state"`
	Finding  string `json:"finding,omitempty"`
}

type Draft struct {
	Path        string `json:"path"`
	Replacement string `json:"replacement"`
}

type Report struct {
	Parent      Node   `json:"parent"`
	Children    []Node `json:"children"`
	MaxDepth    int    `json:"max_depth"`
	CountLimit  int    `json:"count_limit"`
	WorkBudget  int    `json:"work_budget"`
	Reserved    int    `json:"reserved"`
	Draft       *Draft `json:"draft,omitempty"`
}

type childInput struct {
	role Role
	text string
}

type worker interface {
	review(context.Context, childInput) (string, error)
}

type localWorker struct {
	used bool // guards accidental reuse of an isolated provider instance
}

func (w *localWorker) review(ctx context.Context, input childInput) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if w.used {
		return "", ErrFinding
	}
	w.used = true
	switch input.role {
	case Structure:
		if !strings.HasPrefix(input.text, "# ") || strings.Contains(input.text, "\n") {
			return "", ErrFinding
		}
	case Copy:
		if !strings.HasSuffix(input.text, ".") || strings.Contains(input.text, "\n") {
			return "", ErrFinding
		}
	default:
		return "", ErrScope
	}
	return input.text, nil
}

type result struct {
	index int
	role  Role
	value string
	err   error
}

func Run(ctx context.Context, permit Permit) (Report, error) {
	return run(ctx, permit, func() worker { return new(localWorker) })
}

func run(ctx context.Context, permit Permit, newWorker func() worker) (Report, error) {
	report := Report{
		Parent: Node{ID: ParentID}, Children: make([]Node, 0, maxCount),
		MaxDepth: 1, CountLimit: permit.MaxChildren, WorkBudget: permit.WorkBudget,
	}
	inputs, err := authorize(permit)
	if err != nil {
		report.Parent.State = Denied
		return report, err
	}
	if err := ctx.Err(); err != nil {
		report.Parent.State = Cancelled
		return report, err
	}
	report.Reserved = len(inputs)
	drain := make(chan result, len(inputs))
	for i, input := range inputs {
		instance := newWorker()
		childCtx, cancel := context.WithCancel(ctx)
		go func(index int, in childInput, p worker, actorCtx context.Context, done context.CancelFunc) {
			// Avoid inheriting arbitrary context values or provider state in
			// the child. actorCtx is the parent's cancellation scope only.
			value, err := p.review(readOnlyContext{parent: actorCtx}, in)
			done()
			drain <- result{index: index, role: in.role, value: value, err: err}
		}(i, input, instance, childCtx, cancel)
	}
	ordered := make([]result, len(inputs))
	for range inputs {
		r := <-drain
		ordered[r.index] = r
	}
	var failed error
	for i, r := range ordered {
		node := Node{ID: ParentID + "/" + string(r.role), ParentID: ParentID, Role: r.role, Depth: 1}
		switch {
		case errors.Is(r.err, context.Canceled) || errors.Is(r.err, context.DeadlineExceeded):
			node.State = Cancelled
			failed = errors.Join(failed, r.err)
		case r.err != nil:
			node.State = Failed
			failed = errors.Join(failed, r.err)
		case r.value != inputs[i].text:
			node.State = Failed
			failed = errors.Join(failed, ErrFinding)
		default:
			node.State, node.Finding = Completed, r.value
		}
		report.Children = append(report.Children, node)
	}
	if err := ctx.Err(); err != nil {
		report.Parent.State = Cancelled
		return report, err
	}
	if failed != nil {
		report.Parent.State = Failed
		return report, failed
	}
	if len(ordered) != maxCount {
		report.Parent.State = Partial
		return report, nil
	}
	report.Parent.State = Completed
	report.Draft = &Draft{Path: Path, Replacement: ordered[0].value + "\n\n" + ordered[1].value + "\n"}
	return report, nil
}

type readOnlyContext struct{ parent context.Context }

func (c readOnlyContext) Deadline() (time.Time, bool) { return c.parent.Deadline() }
func (c readOnlyContext) Done() <-chan struct{}        { return c.parent.Done() }
func (c readOnlyContext) Err() error                   { return c.parent.Err() }
func (readOnlyContext) Value(any) any                  { return nil }

func authorize(p Permit) ([]childInput, error) {
	if p.MaxChildren < 1 || p.MaxChildren > maxCount || p.WorkBudget < 0 || p.WorkBudget > maxUnits ||
		len(p.Roles) > p.MaxChildren || len(p.Roles) > p.WorkBudget {
		return nil, ErrLimit
	}
	if len(p.Roles) == 0 {
		return nil, ErrScope
	}
	set := make(map[Role]bool, maxCount)
	for _, role := range p.Roles {
		if (role != Structure && role != Copy) || set[role] {
			return nil, fmt.Errorf("%w: select each fixed role at most once", ErrScope)
		}
		set[role] = true
	}
	inputs := make([]childInput, 0, maxCount)
	if set[Structure] {
		inputs = append(inputs, childInput{Structure, heading})
	}
	if set[Copy] {
		inputs = append(inputs, childInput{Copy, copyLine})
	}
	return inputs, nil
}
