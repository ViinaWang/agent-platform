package leases

import (
	"errors"
	"fmt"
)

type DemoReport struct {
	Version           int      `json:"version"`
	Workers           int      `json:"workers"`
	Tasks             int      `json:"tasks"`
	Tick              int64    `json:"virtual_tick"`
	Requeued          []TaskID `json:"requeued"`
	OldEpoch          uint64   `json:"old_epoch"`
	ReplacementEpoch  uint64   `json:"replacement_epoch"`
	ReplacementWorker WorkerID `json:"replacement_worker"`
	RejectedWrites    int      `json:"rejected_writes"`
	Completed         int      `json:"completed"`
	Canceled          int      `json:"canceled"`
}

// Demonstrate exercises expiration, a replacement on another worker, and
// cancellation. The scenario makes no assumptions about wall time.
func Demonstrate() (DemoReport, error) {
	c, err := New(3)
	if err != nil {
		return DemoReport{}, err
	}
	for range 4 {
		if _, err := c.Submit(); err != nil {
			return DemoReport{}, err
		}
	}
	old, err := c.Assign(1)
	if err != nil {
		return DemoReport{}, err
	}
	early, err := c.Assign(2)
	if err != nil {
		return DemoReport{}, err
	}
	if _, err := c.Assign(3); err != nil {
		return DemoReport{}, err
	}
	if _, err := c.AdvanceTo(1); err != nil {
		return DemoReport{}, err
	}
	if err := c.Complete(early); err != nil {
		return DemoReport{}, err
	}
	remaining, err := c.Assign(2)
	if err != nil {
		return DemoReport{}, err
	}
	expired, err := c.AdvanceTo(3)
	if err != nil {
		return DemoReport{}, err
	}
	replacement, err := c.Assign(3)
	if err != nil {
		return DemoReport{}, err
	}
	if replacement.TaskID != old.TaskID || replacement.Epoch <= old.Epoch {
		return DemoReport{}, errors.New("replacement did not preserve task ID and advance its epoch")
	}
	if err := c.Complete(old); !errors.Is(err, ErrStaleLease) {
		return DemoReport{}, fmt.Errorf("unfenced old grant: %v", err)
	}
	rejected := 1
	canceled, err := c.Assign(1)
	if err != nil {
		return DemoReport{}, err
	}
	if !c.Cancel(canceled.TaskID) {
		return DemoReport{}, errors.New("failed to cancel active grant")
	}
	if err := c.Complete(canceled); !errors.Is(err, ErrStaleLease) {
		return DemoReport{}, fmt.Errorf("unfenced canceled grant: %v", err)
	}
	rejected++
	for _, grant := range []Lease{remaining, replacement} {
		if err := c.Complete(grant); err != nil {
			return DemoReport{}, err
		}
	}
	r := DemoReport{
		Version: 1, Workers: WorkerCount, Tasks: len(c.tasks), Tick: c.Now(),
		Requeued: expired, OldEpoch: old.Epoch, ReplacementEpoch: replacement.Epoch,
		ReplacementWorker: replacement.WorkerID, RejectedWrites: rejected,
	}
	for _, t := range c.tasks {
		switch t.State {
		case Done:
			r.Completed++
		case Canceled:
			r.Canceled++
		default:
			return DemoReport{}, errors.New("demo left a nonterminal task")
		}
	}
	return r, nil
}
