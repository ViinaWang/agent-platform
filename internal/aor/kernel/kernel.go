// Package kernel implements a single-owner step executor for finite, simulated
// task programs. It never sleeps in wall time or dispatches external commands.
package kernel

import (
	"container/heap"
	"context"
	"errors"
)

const (
	MaxTasks = 10000 // lifetime record limit, including descendants
	MaxDepth = 8
	MaxDelay = 1000 // virtual ticks per leaf
)

var (
	errStalled = errors.New("active tasks have no wake source")
	ErrFull = errors.New("active task capacity reached")
	ErrLimit = errors.New("lifetime task limit reached")
	ErrInvalid = errors.New("invalid configuration or task")
)

type State string

const (
	Ready State = "ready"
	Running State = "running"
	Sleeping State = "sleeping"
	Joining State = "joining"
	Done State = "done"
	Failed State = "failed"
	Canceled State = "canceled"
)

func (s State) Terminal() bool { return s == Done || s == Failed || s == Canceled }

// Program builds a finite child chain. Only the leaf sleeps and can fail.
type Program struct {
	Depth int  `json:"depth"`
	Delay int  `json:"delay_ticks"`
	Fail  bool `json:"fail"`
}

type Task struct {
	ID int
	Parent int
	Child int
	State State
	Reason string
}

type Event struct {
	Seq int
	Tick int64
	ID int
	State State
	Reason string
}

type record struct {
	Task
	program Program
	waited bool
	timer *timer
	hold reservation
}

type timer struct {
	id int
	when int64
	order int
	index int
}

type timers []*timer

func (q timers) Len() int { return len(q) }
func (q timers) Less(i, j int) bool {
	if q[i].when == q[j].when { return q[i].order < q[j].order }
	return q[i].when < q[j].when
}
func (q timers) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].index, q[j].index = i, j
}
func (q *timers) Push(v any) {
	t := v.(*timer)
	t.index = len(*q)
	*q = append(*q, t)
}
func (q *timers) Pop() any {
	old := *q
	i := len(old)-1
	t := old[i]
	old[i] = nil
	*q = old[:i]
	t.index = -1
	return t
}

// Kernel is driven serially by its owner. FIFO entries and timers never consume
// an execution slot between calls to Step. Admission counts all live records,
// including joins and sleeps, not just the ready queue.
type Kernel struct {
	capacity int
	active int
	now int64
	tasks []*record
	ready []int
	sleep timers
	events []Event
	journal []operation
	budget *budgetLedger
}

func New(capacity int) (*Kernel, error) {
	if capacity < 1 || capacity > MaxTasks { return nil, ErrInvalid }
	return &Kernel{capacity: capacity}, nil
}

func (k *Kernel) Now() int64 { return k.now }
func (k *Kernel) Active() int { return k.active }
func (k *Kernel) Count() int { return len(k.tasks) }

func (k *Kernel) Task(id int) (Task, bool) {
	if id <= 0 || id > len(k.tasks) { return Task{}, false }
	return k.tasks[id-1].Task, true
}

// Events returns an independent snapshot. The lifetime record limit bounds
// trace storage because each fixed program has finitely many state changes.
func (k *Kernel) Events() []Event { return append([]Event(nil), k.events...) }

func (k *Kernel) move(t *record, s State, reason string) {
	t.State, t.Reason = s, reason
	k.events = append(k.events, Event{len(k.events)+1, k.now, t.ID, s, reason})
}

func (k *Kernel) enqueue(t *record, reason string) {
	k.move(t, Ready, reason)
	k.ready = append(k.ready, t.ID)
}

func (k *Kernel) Submit(p Program) (int, error) {
	id, err := k.admit(0, p)
	if err == nil {
		k.journal = append(k.journal, operation{Kind: opSubmit, Program: &p})
	}
	return id, err
}

func (k *Kernel) admit(parent int, p Program) (int, error) {
	if p.Depth < 0 || p.Depth > MaxDepth || p.Delay < 0 || p.Delay > MaxDelay { return 0, ErrInvalid }
	if k.active >= k.capacity { return 0, ErrFull }
	if len(k.tasks) >= MaxTasks { return 0, ErrLimit }
	hold, err := k.reserve(parent, p)
	if err != nil {
		return 0, err
	}
	id := len(k.tasks)+1
	t := &record{Task: Task{ID: id, Parent: parent}, program: p, hold: hold}
	k.tasks = append(k.tasks, t)
	k.active++
	k.enqueue(t, "admitted")
	return id, nil
}

// Step executes one ready task to a yield or terminal boundary; it does not
// advance virtual time. Child admission is fail-fast rather than waiting for
// a capacity slot held by an ancestor.
func (k *Kernel) Step() bool {
	if len(k.ready) == 0 { return false }
	k.journal = append(k.journal, operation{Kind: opStep})
	id := k.ready[0]
	k.ready = k.ready[1:]
	t := k.tasks[id-1]
	k.spendStep(t)
	k.move(t, Running, "dispatch")
	switch {
	case t.Child != 0:
		child := k.tasks[t.Child-1]
		if child.State == Done {
			k.finish(t, Done, "joined")
		} else {
			k.finish(t, Failed, "child-"+string(child.State))
		}
	case t.program.Depth > 0:
		child := t.program
		child.Depth--
		id, err := k.admit(t.ID, child)
		if err != nil {
			k.finish(t, Failed, err.Error())
		} else {
			t.Child = id
			k.move(t, Joining, "join")
		}
	case !t.waited && t.program.Delay > 0:
		t.waited = true
		k.move(t, Sleeping, "timer")
		t.timer = &timer{id: t.ID, when: k.now+int64(t.program.Delay), order: len(k.events)}
		heap.Push(&k.sleep, t.timer)
	case t.program.Fail:
		k.finish(t, Failed, "injected")
	default:
		k.finish(t, Done, "completed")
	}
	return true
}

// WakeNext moves logical time to the earliest outstanding timer. Timers
// sharing a deadline wake in registration order; ready work takes precedence.
func (k *Kernel) WakeNext() bool {
	if len(k.ready) != 0 || len(k.sleep) == 0 { return false }
	k.journal = append(k.journal, operation{Kind: opWake})
	k.now = k.sleep[0].when
	for len(k.sleep) != 0 && k.sleep[0].when == k.now {
		v := heap.Pop(&k.sleep).(*timer)
		t := k.tasks[v.id-1]
		t.timer = nil
		k.enqueue(t, "wake")
	}
	return true
}

func (k *Kernel) finish(t *record, s State, reason string) {
	k.release(t)
	k.move(t, s, reason)
	k.active--
	if t.Parent != 0 {
		p := k.tasks[t.Parent-1]
		if p.State == Joining && p.Child == t.ID { k.enqueue(p, "child-terminal") }
	}
}

// Cancel marks the subtree parent first. A canceled parent cannot be
// reawakened by its children. A repeated cancellation is a no-op.
func (k *Kernel) Cancel(id int) bool {
	if !k.cancel(id) {
		return false
	}
	k.journal = append(k.journal, operation{Kind: opCancel, ID: id})
	return true
}

func (k *Kernel) cancel(id int) bool {
	if id <= 0 || id > len(k.tasks) { return false }
	t := k.tasks[id-1]
	if t.State.Terminal() { return false }
	if t.State == Ready {
		for i, entry := range k.ready {
			if entry == id {
				k.ready = append(k.ready[:i], k.ready[i+1:]...)
				break
			}
		}
	}
	if t.timer != nil {
		heap.Remove(&k.sleep, t.timer.index)
		t.timer = nil
	}
	k.finish(t, Canceled, "cancel")
	if t.Child != 0 { k.cancel(t.Child) }
	return true
}

// CancelAll is linear even when a large ready queue is canceled. No terminal
// task wakes another during shutdown; every live record receives one event.
func (k *Kernel) CancelAll() {
	if k.active == 0 {
		return
	}
	k.journal = append(k.journal, operation{Kind: opCancelAll})
	k.ready, k.sleep = nil, nil
	for _, t := range k.tasks {
		if !t.State.Terminal() {
			t.timer = nil
			k.release(t)
			k.move(t, Canceled, "cancel")
			k.active--
		}
	}
}

func (k *Kernel) Run(ctx context.Context) error {
	for k.active > 0 {
		if err := ctx.Err(); err != nil {
			k.CancelAll()
			return err
		}
		if !k.Step() && !k.WakeNext() { return errStalled }
	}
	return nil
}
