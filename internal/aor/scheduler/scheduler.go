// Package scheduler contains an independent, deterministic in-memory AOR
// exercise. It models one executor slot, not real remote workers or timers.
package scheduler

import (
	"context"
	"errors"
	"fmt"
)

const MaxTasks = 10000

type State string

const (
	Runnable  State = "runnable"
	Running   State = "running"
	Waiting   State = "waiting"
	Completed State = "completed"
)

type Transition struct {
	TaskID int   `json:"task_id"`
	State  State `json:"kind"`
}

// Demonstrate admits at most MaxTasks tasks. A simulated I/O wait moves
// each task off the only execution slot; an explicit wake pass resumes them
// in FIFO order. No goroutine, timer or real I/O is created for a waiting task.
func Demonstrate(ctx context.Context, tasks int, emit func(Transition) error) error {
	if tasks < 1 || tasks > MaxTasks {
		return fmt.Errorf("tasks must be between 1 and %d", MaxTasks)
	}
	if emit == nil {
		return errors.New("nil transition sink")
	}
	move := func(task int, to State) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return emit(Transition{TaskID: task, State: to})
	}
	ready := make([]int, 0, tasks)
	for task := 1; task <= tasks; task++ {
		if err := move(task, Runnable); err != nil {
			return err
		}
		ready = append(ready, task)
	}
	waiting := make([]int, 0, tasks)
	for _, task := range ready {
		if err := move(task, Running); err != nil {
			return err
		}
		if err := move(task, Waiting); err != nil {
			return err
		}
		waiting = append(waiting, task)
	}
	ready = ready[:0]
	for _, task := range waiting {
		if err := move(task, Runnable); err != nil {
			return err
		}
		ready = append(ready, task)
	}
	for _, task := range ready {
		if err := move(task, Running); err != nil {
			return err
		}
		if err := move(task, Completed); err != nil {
			return err
		}
	}
	return nil
}
