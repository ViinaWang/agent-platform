package kernel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"reflect"
	"testing"
)

func withBudget(t *testing.T, capacity, steps, slots int) *Kernel {
	t.Helper()
	k, err := NewWithBudget(capacity, BudgetLimits{Steps: steps, AgentSlots: slots})
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func wantUsage(t *testing.T, k *Kernel, want BudgetUsage) {
	t.Helper()
	if got, ok := k.Budget(); !ok || got != want {
		t.Fatalf("got %+v (%v), want %+v", got, ok, want)
	}
	checkBudgetInvariants(t, k)
}

func checkBudgetInvariants(t *testing.T, k *Kernel) {
	t.Helper()
	u := k.budget.usage
	if u.StepsSpent < 0 || u.StepsReserved < 0 || u.AgentSlotsReserved < k.Active() ||
		u.StepsSpent+u.StepsReserved > k.budget.limits.Steps || u.AgentSlotsReserved > k.budget.limits.AgentSlots {
		t.Fatal("ledger exceeded configured limits", u, k.budget.limits)
	}
	var hold reservation
	var dispatched int
	for _, task := range k.tasks {
		if task.hold.steps < 0 || task.hold.slots < 0 || (task.State.Terminal() && task.hold != (reservation{})) {
			t.Fatalf("invalid per-task reservation %+v", task)
		}
		hold.steps += task.hold.steps
		hold.slots += task.hold.slots
	}
	for _, e := range k.Events() {
		if e.State == Running {
			dispatched++
		}
	}
	if hold.steps != u.StepsReserved || hold.slots != u.AgentSlotsReserved || dispatched != u.StepsSpent {
		t.Fatalf("ledger does not match grants and dispatches: %+v, %+v/%d", u, hold, dispatched)
	}
	checkInvariants(t, k)
}

func TestBudgetReserveTransferSettlementAndCancellation(t *testing.T) {
	k := withBudget(t, 4, 8, 4)
	heavy := Program{Depth: 1, Delay: 2}
	parent := submit(t, k, heavy)
	submit(t, k, heavy)
	wantUsage(t, k, BudgetUsage{StepsReserved: 8, AgentSlotsReserved: 4})
	if id, err := k.Submit(Program{}); id != 0 || !errors.Is(err, ErrBudgetExhausted) || k.Count() != 2 {
		t.Fatal("over-admission mutated state", id, err)
	}
	k.Step()
	wantUsage(t, k, BudgetUsage{StepsSpent: 1, StepsReserved: 7, AgentSlotsReserved: 4})
	if from, to := k.tasks[parent-1].hold, k.tasks[2].hold; from != (reservation{1, 1}) || to != (reservation{2, 1}) {
		t.Fatal("split did not preserve ancestor join and child grant", from, to)
	}
	if !k.Cancel(parent) || k.Cancel(parent) {
		t.Fatal("cancel must release once")
	}
	wantUsage(t, k, BudgetUsage{StepsSpent: 1, StepsReserved: 4, AgentSlotsReserved: 2})
	if id, err := k.Submit(heavy); id != 0 || !errors.Is(err, ErrBudgetExhausted) {
		t.Fatal("canceled dispatch was incorrectly credited", id, err)
	}
	if id := submit(t, k, Program{Depth: 1}); id != 4 {
		t.Fatal("rejected admission consumed an ID", id)
	}
	drain(t, k)
	wantUsage(t, k, BudgetUsage{StepsSpent: 8})
	if _, err := k.Submit(Program{}); !errors.Is(err, ErrBudgetExhausted) {
		t.Fatal("spent step budget was reused", err)
	}
}

func TestBudgetFailedChildAdmissionAndBulkCancel(t *testing.T) {
	k := withBudget(t, 2, 12, 5)
	p := Program{Depth: 1, Delay: 3}
	first := submit(t, k, p)
	submit(t, k, p)
	k.Step()
	r, _ := k.Task(first)
	if !r.State.Terminal() || r.Reason != ErrFull.Error() {
		t.Fatal(r)
	}
	wantUsage(t, k, BudgetUsage{StepsSpent: 1, StepsReserved: 4, AgentSlotsReserved: 2})
	k.Step()
	k.Step()
	wantUsage(t, k, BudgetUsage{StepsSpent: 3, StepsReserved: 2, AgentSlotsReserved: 2})
	k.CancelAll()
	k.CancelAll()
	wantUsage(t, k, BudgetUsage{StepsSpent: 3})
	submit(t, k, p)
	drain(t, k)
	wantUsage(t, k, BudgetUsage{StepsSpent: 7})
}

func TestBudgetLimitsAndFullCapacity(t *testing.T) {
	for _, conf := range []BudgetLimits{{}, {1, 0}, {0, 1}, {MaxStepBudget + 1, 1}, {1, MaxTasks + 1}} {
		if _, err := NewWithBudget(2, conf); !errors.Is(err, ErrInvalid) {
			t.Fatal(conf, err)
		}
	}
	k := withBudget(t, 4, 10, 2)
	submit(t, k, Program{Depth: 1})
	want := BudgetUsage{StepsReserved: 3, AgentSlotsReserved: 2}
	if _, err := k.Submit(Program{}); !errors.Is(err, ErrBudgetExhausted) {
		t.Fatal("agent slots not enforced independently", err)
	}
	wantUsage(t, k, want)
	k = withBudget(t, MaxTasks, MaxStepBudget, MaxTasks)
	for range MaxTasks {
		submit(t, k, Program{Delay: 1})
	}
	wantUsage(t, k, BudgetUsage{StepsReserved: MaxStepBudget, AgentSlotsReserved: MaxTasks})
	drain(t, k)
	wantUsage(t, k, BudgetUsage{StepsSpent: MaxStepBudget})
}

func TestBudgetSeededConservation(t *testing.T) {
	for seed := int64(0); seed < 24; seed++ {
		r := rand.New(rand.NewSource(seed))
		k := withBudget(t, 8, 40, 9)
		prior := 0
		for range 125 {
			switch r.Intn(6) {
			case 0, 1:
				_, err := k.Submit(Program{Depth: r.Intn(3), Delay: r.Intn(5), Fail: r.Intn(4) == 0})
				if err != nil && !errors.Is(err, ErrFull) && !errors.Is(err, ErrBudgetExhausted) {
					t.Fatal(seed, err)
				}
			case 2:
				k.Step()
			case 3:
				k.WakeNext()
			case 4:
				k.Cancel(r.Intn(k.Count() + 1))
			case 5:
				k.CancelAll()
			}
			if stepSpent := k.budget.usage.StepsSpent; stepSpent < prior {
				t.Fatalf("seed %d: spent balance fell", seed)
			} else {
				prior = stepSpent
			}
			checkBudgetInvariants(t, k)
		}
		drain(t, k)
		checkBudgetInvariants(t, k)
	}
}

func TestBudgetCheckpointV1CompatibilityAndV2Replay(t *testing.T) {
	payload := []byte(`{"capacity":1,"operations":[{"kind":"submit","program":{"depth":0,"delay_ticks":2,"fail":false}}]}`)
	v1 := []byte(`{"version":1,"payload":` + string(payload) + `,"sha256":"` + payloadDigest(payload) + `"}`)
	legacy := restorePoint(t, v1)
	if _, enabled := legacy.Budget(); enabled || !bytes.Equal(v1, savePoint(t, legacy)) {
		t.Fatal("v1 baseline changed")
	}
	drain(t, legacy)
	if legacy.Now() != 2 {
		t.Fatal("v1 timer was lost")
	}

	k := withBudget(t, 3, 5, 3)
	parent := submit(t, k, Program{Depth: 1, Delay: 2})
	k.Step()
	k.Step()
	before := BudgetUsage{StepsSpent: 2, StepsReserved: 2, AgentSlotsReserved: 2}
	wantUsage(t, k, before)
	v2 := savePoint(t, k)
	var hdr checkpointEnvelope
	if err := json.Unmarshal(v2, &hdr); err != nil || hdr.Version != 2 {
		t.Fatalf("budget snapshot is not v2: %v %v", hdr.Version, err)
	}
	resumed := restorePoint(t, v2)
	wantUsage(t, resumed, before)
	if !bytes.Equal(v2, savePoint(t, resumed)) || !reflect.DeepEqual(k.Events(), resumed.Events()) {
		t.Fatal("v2 replay changed events or checkpoint")
	}
	// A syntactically valid journal must not permit a root beyond its budget.
	invalid, err := encodeVersionedCheckpoint(2, budgetCheckpointState{
		Capacity: 1,
		Limits:   BudgetLimits{Steps: 1, AgentSlots: 1},
		Ops:      []operation{{Kind: opSubmit, Program: &Program{Delay: 1}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(bytes.NewReader(invalid)); !errors.Is(err, ErrCheckpointCorrupt) {
		t.Fatal("over-budget journal was accepted", err)
	}
	for _, execution := range []*Kernel{k, resumed} {
		if !execution.Cancel(parent) || execution.Cancel(parent) {
			t.Fatal("expected one effective cancellation")
		}
		wantUsage(t, execution, BudgetUsage{StepsSpent: 2})
		if _, err := execution.Submit(Program{Depth: 1, Delay: 1}); !errors.Is(err, ErrBudgetExhausted) {
			t.Fatal("restored spend was credited", err)
		}
		submit(t, execution, Program{})
		if err := execution.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		wantUsage(t, execution, BudgetUsage{StepsSpent: 3})
	}
	if !reflect.DeepEqual(k.Events(), resumed.Events()) {
		t.Fatal("resumed cancellation and run differ from uninterrupted trace")
	}
}
