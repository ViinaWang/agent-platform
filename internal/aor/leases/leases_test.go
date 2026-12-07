package leases

import (
	"errors"
	"math/rand"
	"reflect"
	"testing"
)

func setup(t *testing.T, ttl int64, n int) *Coordinator {
	t.Helper()
	c, err := New(ttl)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= n; i++ {
		if id, err := c.Submit(); err != nil || id != TaskID(i) {
			t.Fatalf("submission %d: %d %v", i, id, err)
		}
	}
	return c
}

func assign(t *testing.T, c *Coordinator, worker WorkerID, want TaskID) Lease {
	t.Helper()
	got, err := c.Assign(worker)
	if err != nil || got.TaskID != want || got.WorkerID != worker {
		t.Fatalf("assigned %+v, want task %d and worker %d (%v)", got, want, worker, err)
	}
	return got
}

func advance(t *testing.T, c *Coordinator, tick int64, want ...TaskID) {
	t.Helper()
	got, err := c.AdvanceTo(tick)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("advanced to %d: got %v, want %v (%v)", tick, got, want, err)
	}
	checkInvariants(t, c)
}

func checkInvariants(t *testing.T, c *Coordinator) {
	t.Helper()
	seen := make(map[TaskID]bool)
	for _, id := range c.ready {
		r, ok := c.Task(id)
		if !ok || r.State != Ready || seen[id] || r.Lease != (Lease{}) {
			t.Fatalf("invalid ready queue: id=%d task=%+v", id, r)
		}
		seen[id] = true
	}
	for i, l := range c.workers {
		if l == (Lease{}) {
			continue
		}
		r, ok := c.Task(l.TaskID)
		if !ok || r.State != Leased || seen[l.TaskID] || r.Lease != l ||
			l.WorkerID != WorkerID(i+1) || l.Epoch != r.Epoch || l.Epoch == 0 ||
			l.ExpiresAt <= c.Now() || l.issuer == nil || l.issuer != c.issuer {
			t.Fatalf("invalid live grant: lease=%+v task=%+v", l, r)
		}
		seen[l.TaskID] = true
	}
	for i, r := range c.tasks {
		if r.ID != TaskID(i+1) {
			t.Fatal("task ID changed", r)
		}
		switch r.State {
		case Ready, Leased:
			if !seen[r.ID] {
				t.Fatal("task dropped", r)
			}
		case Done, Canceled:
			if seen[r.ID] || r.Lease != (Lease{}) {
				t.Fatal("terminal task retained a lease", r)
			}
		default:
			t.Fatal("invalid task state", r)
		}
	}
}

func TestExpiryPreservesFIFOAndFencesDifferentWorker(t *testing.T) {
	c := setup(t, 3, 5)
	old1 := assign(t, c, 3, 1)
	old2 := assign(t, c, 2, 2)
	advance(t, c, 1)
	old3 := assign(t, c, 1, 3)
	advance(t, c, 2)
	advance(t, c, 4, 1, 2, 3) // Same-deadline order is not worker slot order.
	for _, stale := range []Lease{old1, old2, old3} {
		if err := c.Complete(stale); !errors.Is(err, ErrStaleLease) {
			t.Fatal("expired result was applied", err)
		}
	}
	assign(t, c, 3, 4)
	assign(t, c, 2, 5)
	replacement := assign(t, c, 1, 1)
	if replacement.Epoch != old1.Epoch+1 {
		t.Fatal("epoch did not advance", replacement)
	}
	if err := c.Complete(old1); !errors.Is(err, ErrStaleLease) {
		t.Fatal("old worker's result was applied", err)
	}
	if got, _ := c.Task(1); got.State != Leased || got.Lease != replacement {
		t.Fatal("rejected write modified task", got)
	}
	if err := c.Complete(replacement); err != nil {
		t.Fatal(err)
	}
	assign(t, c, 1, 2)
	checkInvariants(t, c)
}

func TestDeadlineAndOldEpochOnSameWorker(t *testing.T) {
	c := setup(t, 2, 2)
	early := assign(t, c, 1, 1)
	old := assign(t, c, 2, 2)
	advance(t, c, 1)
	if err := c.Complete(early); err != nil {
		t.Fatal("grant should work one tick before deadline", err)
	}
	if err := c.Complete(early); !errors.Is(err, ErrStaleLease) {
		t.Fatal("duplicate completion accepted", err)
	}
	advance(t, c, old.ExpiresAt, old.TaskID)
	if err := c.Complete(old); !errors.Is(err, ErrStaleLease) {
		t.Fatal("write accepted at exclusive deadline", err)
	}
	current := assign(t, c, old.WorkerID, old.TaskID)
	staleEpoch := current
	staleEpoch.Epoch = old.Epoch // All other comparisons intentionally match.
	wrongWorker := current
	wrongWorker.WorkerID = 3
	wrongDeadline := current
	wrongDeadline.ExpiresAt++
	for _, invalid := range []Lease{staleEpoch, wrongWorker, wrongDeadline, {TaskID: -1}} {
		if err := c.Complete(invalid); !errors.Is(err, ErrStaleLease) {
			t.Fatal("invalid grant accepted", invalid, err)
		}
	}
	if err := c.Complete(current); err != nil {
		t.Fatal(err)
	}
	checkInvariants(t, c)
}

func TestCancellationReleasesSlotsAndDoesNotResurrectTasks(t *testing.T) {
	c := setup(t, 5, 3)
	grant := assign(t, c, 1, 1)
	if !c.Cancel(2) || !c.Cancel(1) || c.Cancel(2) || c.Cancel(1) || c.Cancel(-1) {
		t.Fatal("cancel must only affect live tasks once")
	}
	next := assign(t, c, 1, 3)
	advance(t, c, 4)
	if err := c.Complete(grant); !errors.Is(err, ErrStaleLease) {
		t.Fatal("canceled worker wrote after reuse", err)
	}
	if err := c.Complete(next); err != nil {
		t.Fatal("rejected stale write clobbered new grant", err)
	}
	advance(t, c, 5)
	if _, err := c.Assign(1); !errors.Is(err, ErrNoTask) {
		t.Fatal("canceled task reappeared", err)
	}
	for _, id := range []TaskID{1, 2} {
		if got, _ := c.Task(id); got.State != Canceled {
			t.Fatal(got)
		}
	}
	checkInvariants(t, c)
}

func TestInvalidOperationsDoNotConsumeReadyTasksOrEpochs(t *testing.T) {
	for _, duration := range []int64{-1, 0, MaxTick + 1} {
		if _, err := New(duration); !errors.Is(err, ErrTimeRange) {
			t.Fatal(duration, err)
		}
	}
	c := setup(t, 2, 2)
	if _, err := c.Assign(0); !errors.Is(err, ErrInvalidWorker) {
		t.Fatal(err)
	}
	assign(t, c, 1, 1)
	if _, err := c.Assign(1); !errors.Is(err, ErrWorkerBusy) {
		t.Fatal(err)
	}
	advance(t, c, 1)
	for _, tick := range []int64{0, MaxTick + 1} {
		if _, err := c.AdvanceTo(tick); !errors.Is(err, ErrTimeRange) || c.Now() != 1 {
			t.Fatal(err)
		}
	}
	advance(t, c, MaxTick-1, 1)
	if _, err := c.Assign(2); !errors.Is(err, ErrTimeRange) {
		t.Fatal(err)
	}
	if got, _ := c.Task(2); got.State != Ready || got.Epoch != 0 {
		t.Fatal(got)
	}
	checkInvariants(t, c)
}

func TestLifetimeRecordLimit(t *testing.T) {
	c := setup(t, 1, MaxTasks)
	c.Cancel(1)
	if _, err := c.Submit(); !errors.Is(err, ErrTaskLimit) {
		t.Fatal(err)
	}
	checkInvariants(t, c)
}

func TestSeededLeaseInterleavings(t *testing.T) {
	for seed := int64(0); seed < 24; seed++ {
		r := rand.New(rand.NewSource(seed))
		c := setup(t, 1+int64(r.Intn(5)), 3)
		var known []Lease
		for range 250 {
			before := append([]Task(nil), c.tasks...)
			switch r.Intn(5) {
			case 0:
				c.Submit()
			case 1:
				w := WorkerID(1 + r.Intn(WorkerCount))
				if l, err := c.Assign(w); err == nil {
					known = append(known, l)
				} else if !errors.Is(err, ErrWorkerBusy) && !errors.Is(err, ErrNoTask) {
					t.Fatal(seed, err)
				}
			case 2:
				if _, err := c.AdvanceTo(c.Now() + int64(r.Intn(7))); err != nil {
					t.Fatal(seed, err)
				}
			case 3:
				if len(known) != 0 {
					l := known[r.Intn(len(known))]
					task, _ := c.Task(l.TaskID)
					valid := task.State == Leased && task.Lease == l
					got := c.Complete(l)
					if valid && got != nil || !valid && (!errors.Is(got, ErrStaleLease) || !reflect.DeepEqual(before, c.tasks)) {
						t.Fatal(seed, task, l, got)
					}
				}
			case 4:
				c.Cancel(TaskID(r.Intn(len(c.tasks) + 1)))
			}
			for i, old := range before {
				now := c.tasks[i]
				if now.Epoch < old.Epoch || now.Epoch > old.Epoch+1 ||
					((old.State == Done || old.State == Canceled) && now != old) {
					t.Fatal("unstable epoch or terminal state", seed, old, now)
				}
			}
			checkInvariants(t, c)
		}
	}
}

func TestReceiptCannotCrossCoordinators(t *testing.T) {
	a, b := setup(t, 3, 2), setup(t, 3, 2)
	local, foreign := assign(t, a, 1, 1), assign(t, b, 1, 1)
	bare := foreign
	bare.issuer = nil
	compare := local
	compare.issuer = nil
	if compare != bare {
		t.Fatal("fixture must have identical public lease fields")
	}
	before := append([]Task(nil), a.tasks...)
	ready := append([]TaskID(nil), a.ready...)
	workers, tick := a.workers, a.Now()
	for _, receipt := range []Lease{foreign, bare} {
		if err := a.Complete(receipt); !errors.Is(err, ErrStaleLease) {
			t.Fatal("accepted unowned receipt", err)
		}
		if !reflect.DeepEqual(before, a.tasks) || !reflect.DeepEqual(ready, a.ready) || workers != a.workers || a.Now() != tick {
			t.Fatal("rejected receipt mutated the coordinator")
		}
		checkInvariants(t, a)
		checkInvariants(t, b)
	}
	if err := a.Complete(local); err != nil {
		t.Fatal("local receipt no longer works", err)
	}
	if err := b.Complete(foreign); err != nil {
		t.Fatal("foreign receipt did not work at origin", err)
	}
}
