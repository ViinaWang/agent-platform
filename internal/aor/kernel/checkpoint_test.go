package kernel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func savePoint(t *testing.T, k *Kernel) []byte {
	t.Helper()
	data, err := k.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func restorePoint(t *testing.T, data []byte) *Kernel {
	t.Helper()
	k, err := Restore(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	checkInvariants(t, k)
	return k
}

func drain(t *testing.T, k *Kernel) {
	t.Helper()
	if err := k.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	checkInvariants(t, k)
}

func TestCheckpointAtEveryBoundary(t *testing.T) {
	newWorkload := func() *Kernel {
		k := fresh(t, 7)
		submit(t, k, Program{Depth: 2, Delay: 3})
		submit(t, k, Program{Depth: 1, Delay: 3, Fail: true})
		submit(t, k, Program{})
		return k
	}
	src, expected := newWorkload(), newWorkload()
	drain(t, expected)
	for {
		state := savePoint(t, src)
		recovered := restorePoint(t, state)
		if !bytes.Equal(state, savePoint(t, recovered)) || !reflect.DeepEqual(src.Events(), recovered.Events()) {
			t.Fatal("restore changed checkpoint or emitted duplicate transitions")
		}
		if !reflect.DeepEqual(src.ready, recovered.ready) || !reflect.DeepEqual(src.sleep, recovered.sleep) {
			t.Fatal("restore changed ready/timer order")
		}
		for id := 1; id <= src.Count(); id++ {
			before, _ := src.Task(id)
			after, _ := recovered.Task(id)
			if before != after {
				t.Fatalf("task %d differs: %+v vs %+v", id, before, after)
			}
		}
		drain(t, recovered)
		if !reflect.DeepEqual(expected.Events(), recovered.Events()) {
			t.Fatal("resumed trace does not match uninterrupted execution")
		}
		if id := submit(t, recovered, Program{}); id != recovered.Count() || id != expected.Count()+1 {
			t.Fatal("did not restore the ID allocator", id)
		}
		if !src.Step() && !src.WakeNext() {
			break
		}
	}
	drain(t, src)
	if src.Active() != 0 || src.Now() != 3 {
		t.Fatal("original schedule did not finish")
	}
}

func TestCheckpointAfterMixedTerminalCancellation(t *testing.T) {
	k := fresh(t, 7)
	done := submit(t, k, Program{})
	parent := submit(t, k, Program{Depth: 1, Delay: 5})
	sleeping := submit(t, k, Program{Delay: 5})
	for range 4 {
		k.Step()
	}
	ready := submit(t, k, Program{})
	if !k.Cancel(sleeping) {
		t.Fatal("expected individual cancellation")
	}
	k = restorePoint(t, savePoint(t, k))
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if err := k.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	k = restorePoint(t, savePoint(t, k))
	for id, want := range map[int]State{done: Done, parent: Canceled, sleeping: Canceled, ready: Canceled, 4: Canceled} {
		rec, _ := k.Task(id)
		if rec.State != want {
			t.Fatalf("task %d: got %s, want %s", id, rec.State, want)
		}
	}
	if k.Now() != 0 || k.Active() != 0 || k.Step() || k.WakeNext() {
		t.Fatal("cancellation did not drain the live scheduler")
	}
	if id := submit(t, k, Program{}); id != 6 {
		t.Fatal("task admission did not recover", id)
	}
	drain(t, k)
}

func TestCheckpointCorruptionAndVersion(t *testing.T) {
	k := fresh(t, 1)
	submit(t, k, Program{Delay: 1})
	state := savePoint(t, k)
	var env checkpointEnvelope
	if err := json.Unmarshal(state, &env); err != nil {
		t.Fatal(err)
	}
	env.SHA256 = "deadbeef"
	badHash, _ := json.Marshal(env)
	impossible, _ := encodeCheckpoint(checkpointState{Capacity: 1, Ops: []operation{{Kind: opStep}}})
	unknownOp, _ := encodeCheckpoint(checkpointState{Capacity: 1, Ops: []operation{{Kind: "invented"}}})
	malformedOp, _ := encodeCheckpoint(checkpointState{Capacity: 1, Ops: []operation{{Kind: opSubmit, ID: 9}}})
	oversized := bytes.Repeat([]byte{' '}, maxCheckpointBytes+1)
	duplicate := append([]byte(`{"version":1,`), state[1:]...)
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"malformed", state[:len(state)-1], ErrCheckpointCorrupt},
		{"trailing", append(append([]byte(nil), state...), []byte(" {}")...), ErrCheckpointCorrupt},
		{"duplicate field", duplicate, ErrCheckpointCorrupt},
		{"missing version", []byte(`{}`), ErrCheckpointCorrupt},
		{"checksum", badHash, ErrCheckpointCorrupt},
		{"impossible step", impossible, ErrCheckpointCorrupt},
		{"malformed operation", malformedOp, ErrCheckpointCorrupt},
		{"unknown operation", unknownOp, ErrCheckpointCorrupt},
		{"size limit", oversized, ErrCheckpointCorrupt},
		{"future version", []byte(`{"version":3,"new_format":true}`), ErrCheckpointVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Restore(bytes.NewReader(tc.data))
			if got != nil || !errors.Is(err, tc.want) {
				t.Fatalf("expected %v and no kernel; got %v, %v", tc.want, got, err)
			}
		})
	}
}

func TestCheckpointFullLifetimeAndIgnoredOperations(t *testing.T) {
	k := fresh(t, MaxTasks)
	if k.Step() || k.WakeNext() || k.Cancel(1) {
		t.Fatal("empty runtime accepted an operation")
	}
	k.CancelAll()
	empty := restorePoint(t, savePoint(t, k))
	if len(empty.journal) != 0 {
		t.Fatal("checkpoint recorded no-ops")
	}
	for range MaxTasks {
		submit(t, k, Program{Delay: 1})
	}
	drain(t, k)
	roundTrip := restorePoint(t, savePoint(t, k))
	if roundTrip.Now() != 1 || roundTrip.Active() != 0 || !reflect.DeepEqual(k.Events(), roundTrip.Events()) {
		t.Fatal("10k history changed across restore")
	}
}
