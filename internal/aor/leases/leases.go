// Package leases models task grants to three local virtual workers. The
// single owner supplies logical time. Nothing is run on a real worker.
package leases

import (
	"errors"
	"sort"
)

const (
	WorkerCount = 3
	MaxTasks    = 10000
	MaxTick     = 1_000_000
)

var (
	ErrInvalidWorker = errors.New("invalid virtual worker")
	ErrWorkerBusy    = errors.New("virtual worker already holds a lease")
	ErrNoTask        = errors.New("no ready task")
	ErrTaskLimit     = errors.New("virtual task record limit reached")
	ErrStaleLease    = errors.New("write rejected: stale or invalid lease")
	ErrTimeRange     = errors.New("invalid virtual time or lease duration")
)

type WorkerID int
type TaskID int

type State string

const (
	Ready    State = "ready"
	Leased   State = "leased"
	Done     State = "done"
	Canceled State = "canceled"
)

// leaseIssuer is deliberately nonzero-sized: distinct live allocations must
// have distinct addresses, even when their values carry no useful data.
type leaseIssuer byte

// Lease identifies a grant in its issuing Coordinator. It is a fencing token
// for this simulation, not a security credential or a durable identity.
type Lease struct {
	TaskID    TaskID
	WorkerID  WorkerID
	Epoch     uint64
	ExpiresAt int64

	issuer *leaseIssuer
}

type Task struct {
	ID    TaskID
	State State
	Epoch uint64 // greatest granted epoch; zero before the first assignment
	Lease Lease  // nonzero only while leased
}

// Coordinator is single-owner and not safe for concurrent calls. Three
// fixed worker slots each hold at most one live grant. A Coordinator must
// not be copied.
type Coordinator struct {
	issuer  *leaseIssuer
	ttl     int64
	now     int64
	tasks   []Task
	ready   []TaskID
	workers [WorkerCount]Lease
}

func New(ttl int64) (*Coordinator, error) {
	if ttl < 1 || ttl > MaxTick {
		return nil, ErrTimeRange
	}
	return &Coordinator{issuer: new(leaseIssuer), ttl: ttl}, nil
}

func (c *Coordinator) Now() int64 { return c.now }

func (c *Coordinator) Task(id TaskID) (Task, bool) {
	if id < 1 || int(id) > len(c.tasks) {
		return Task{}, false
	}
	return c.tasks[id-1], true
}

func (c *Coordinator) Submit() (TaskID, error) {
	if len(c.tasks) >= MaxTasks {
		return 0, ErrTaskLimit
	}
	id := TaskID(len(c.tasks) + 1)
	c.tasks = append(c.tasks, Task{ID: id, State: Ready})
	c.ready = append(c.ready, id)
	return id, nil
}

// Assign grants the first ready task to an empty worker and advances that
// task's epoch. Rejected assignments consume neither a task nor an epoch.
func (c *Coordinator) Assign(worker WorkerID) (Lease, error) {
	if worker < 1 || worker > WorkerCount {
		return Lease{}, ErrInvalidWorker
	}
	slot := &c.workers[worker-1]
	if *slot != (Lease{}) {
		return Lease{}, ErrWorkerBusy
	}
	if len(c.ready) == 0 {
		return Lease{}, ErrNoTask
	}
	if c.now > MaxTick-c.ttl {
		return Lease{}, ErrTimeRange
	}
	id := c.ready[0]
	c.ready = c.ready[1:]
	t := &c.tasks[id-1]
	t.Epoch++
	t.Lease = Lease{TaskID: id, WorkerID: worker, Epoch: t.Epoch, ExpiresAt: c.now + c.ttl, issuer: c.issuer}
	t.State = Leased
	*slot = t.Lease
	return t.Lease, nil
}

// AdvanceTo expires grants at the exclusive deadline. Already-ready work
// precedes requeues; expired grants are appended in deadline then task ID
// order, independent of iteration order over worker slots.
func (c *Coordinator) AdvanceTo(tick int64) ([]TaskID, error) {
	if tick < c.now || tick > MaxTick {
		return nil, ErrTimeRange
	}
	c.now = tick
	var expired [WorkerCount]Lease
	n := 0
	for _, grant := range c.workers {
		if grant != (Lease{}) && grant.ExpiresAt <= tick {
			expired[n] = grant
			n++
		}
	}
	sort.Slice(expired[:n], func(i, j int) bool {
		if expired[i].ExpiresAt == expired[j].ExpiresAt {
			return expired[i].TaskID < expired[j].TaskID
		}
		return expired[i].ExpiresAt < expired[j].ExpiresAt
	})

	var requeued []TaskID
	for _, grant := range expired[:n] {
		t := &c.tasks[grant.TaskID-1]
		c.release(t, Ready)
		c.ready = append(c.ready, t.ID)
		requeued = append(requeued, t.ID)
	}
	return requeued, nil
}

// Complete accepts exactly the live grant. Completion after expiry, cancel,
// replacement or earlier completion cannot change any state.
func (c *Coordinator) Complete(grant Lease) error {
	if grant.issuer == nil || grant.issuer != c.issuer {
		return ErrStaleLease
	}
	t, found := c.Task(grant.TaskID)
	if !found || t.State != Leased || t.Lease != grant || c.now >= grant.ExpiresAt {
		return ErrStaleLease
	}
	c.release(&c.tasks[grant.TaskID-1], Done)
	return nil
}

func (c *Coordinator) Cancel(id TaskID) bool {
	current, found := c.Task(id)
	if !found || current.State == Done || current.State == Canceled {
		return false
	}
	t := &c.tasks[id-1]
	if current.State == Ready {
		for i, queued := range c.ready {
			if queued == id {
				c.ready = append(c.ready[:i], c.ready[i+1:]...)
				break
			}
		}
		t.State = Canceled
	} else {
		c.release(t, Canceled)
	}
	return true
}

func (c *Coordinator) release(t *Task, state State) {
	c.workers[t.Lease.WorkerID-1] = Lease{}
	t.Lease, t.State = Lease{}, state
}
