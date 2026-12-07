package kernel

import "errors"

const MaxStepBudget = 2 * MaxTasks

var ErrBudgetExhausted = errors.New("synthetic resource budget exhausted")

// BudgetLimits applies to one kernel lifetime. Steps are consumed permanently;
// agent slots are held for live or planned descendants and returned on finish.
type BudgetLimits struct {
	Steps      int `json:"steps"`
	AgentSlots int `json:"agent_slots"`
}

// BudgetUsage separates irrevocably spent steps from resources still held by
// live tasks. Releasing a canceled task never decreases StepsSpent.
type BudgetUsage struct {
	StepsSpent         int `json:"steps_spent"`
	StepsReserved      int `json:"steps_reserved"`
	AgentSlotsReserved int `json:"agent_slots_reserved"`
}

type reservation struct {
	steps int
	slots int
}

type budgetLedger struct {
	limits BudgetLimits
	usage  BudgetUsage
}

func NewWithBudget(capacity int, limits BudgetLimits) (*Kernel, error) {
	if limits.Steps < 1 || limits.Steps > MaxStepBudget || limits.AgentSlots < 1 || limits.AgentSlots > MaxTasks {
		return nil, ErrInvalid
	}
	k, err := New(capacity)
	if err != nil {
		return nil, err
	}
	k.budget = &budgetLedger{limits: limits}
	return k, nil
}

func (k *Kernel) Budget() (BudgetUsage, bool) {
	if k.budget == nil {
		return BudgetUsage{}, false
	}
	return k.budget.usage, true
}

func demand(p Program) reservation {
	// Each ancestor dispatches for spawn and join. The leaf uses one
	// dispatch to exit and one additional dispatch only when it sleeps.
	steps := p.Depth*2 + 1
	if p.Delay > 0 {
		steps++
	}
	return reservation{steps: steps, slots: p.Depth + 1}
}

func (k *Kernel) reserve(parent int, p Program) (reservation, error) {
	if k.budget == nil {
		return reservation{}, nil
	}
	need := demand(p)
	if parent != 0 {
		// Transfer only what was reserved by this ancestor; a child never
		// borrows from other roots or charges the global ledger twice.
		remaining := &k.tasks[parent-1].hold
		if need.steps+1 > remaining.steps || need.slots+1 > remaining.slots {
			return reservation{}, ErrBudgetExhausted
		}
		remaining.steps -= need.steps
		remaining.slots -= need.slots
		return need, nil
	}
	l, u := k.budget.limits, &k.budget.usage
	if need.steps > l.Steps-u.StepsSpent-u.StepsReserved || need.slots > l.AgentSlots-u.AgentSlotsReserved {
		return reservation{}, ErrBudgetExhausted
	}
	u.StepsReserved += need.steps
	u.AgentSlotsReserved += need.slots
	return need, nil
}

func (k *Kernel) spendStep(t *record) {
	if k.budget == nil {
		return
	}
	// The admitted program is immutable; demand reserves every dispatch
	// it can reach. A parent retains its join dispatch after transferring.
	t.hold.steps--
	k.budget.usage.StepsReserved--
	k.budget.usage.StepsSpent++
}

func (k *Kernel) release(t *record) {
	if k.budget == nil {
		return
	}
	k.budget.usage.StepsReserved -= t.hold.steps
	k.budget.usage.AgentSlotsReserved -= t.hold.slots
	t.hold = reservation{}
}
