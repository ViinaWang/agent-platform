package kernel

import "context"

// Scenario is an offline workload, not a request to execute supplied code.
type Scenario struct {
	Name string
	Roots int
	Capacity int
	Seed uint64
	Budget *BudgetLimits
	CancelAfter int // -1 disables deterministic cancellation at a dispatch boundary
}

type Report struct {
	Workload string `json:"workload"`
	Roots int `json:"roots"`
	Tasks int `json:"tasks"`
	Steps int `json:"steps"`
	Ticks int64 `json:"ticks"`
	Done int `json:"done"`
	Failed int `json:"failed"`
	Canceled int `json:"canceled"`
	FaultRoot int `json:"fault_root,omitempty"`
	Budget *BudgetUsage `json:"budget,omitempty"`
}

// Exercise uses only a virtual clock and fixed-length programs. Every root is
// admitted before dispatch. With insufficient space for a subsequent spawn
// the spawning parent fails explicitly; it cannot block the sole executor.
func Exercise(ctx context.Context, s Scenario) (Report, error) {
	var k *Kernel
	var err error
	if s.Budget == nil {
		k, err = New(s.Capacity)
	} else {
		k, err = NewWithBudget(s.Capacity, *s.Budget)
	}
	if err != nil || s.Roots < 1 || s.Roots > MaxTasks || s.CancelAfter < -1 { return Report{}, ErrInvalid }
	if s.Roots > s.Capacity { return Report{}, ErrFull }
	r := Report{Workload:s.Name, Roots:s.Roots}
	switch s.Name {
	case "sleep", "join":
	case "fault":
		r.FaultRoot = 1+int(s.Seed%uint64(s.Roots))
	default:
		return Report{}, ErrInvalid
	}
	for id := 1; id <= s.Roots; id++ {
		p := Program{Delay:1+int((uint64(id)+s.Seed)%3), Fail:r.FaultRoot == id}
		if s.Name != "sleep" { p.Depth = 1 }
		if _, err := k.Submit(p); err != nil { return Report{}, err }
	}
	for k.Active() > 0 {
		if ctx.Err() != nil || r.Steps == s.CancelAfter {
			k.CancelAll()
			err = ctx.Err()
			if err == nil { err = context.Canceled }
			break
		}
		if k.Step() { r.Steps++; continue }
		if !k.WakeNext() { return Report{}, errStalled }
	}
	r.Tasks, r.Ticks = k.Count(), k.Now()
	for id := 1; id <= r.Tasks; id++ {
		t, _ := k.Task(id)
		switch t.State {
		case Done: r.Done++
		case Failed: r.Failed++
		case Canceled: r.Canceled++
		}
	}
	if usage, enabled := k.Budget(); enabled {
		r.Budget = &usage
	}
	return r, err
}
