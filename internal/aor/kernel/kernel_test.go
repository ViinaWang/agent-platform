package kernel

import (
	"context"
	"errors"
	"math/rand"
	"reflect"
	"testing"
)

func fresh(t *testing.T, n int) *Kernel {
	t.Helper()
	k, err := New(n)
	if err != nil { t.Fatal(err) }
	return k
}

func submit(t *testing.T, k *Kernel, p Program) int {
	t.Helper()
	id, err := k.Submit(p)
	if err != nil { t.Fatal(err) }
	return id
}

// Independent representation check after any externally visible boundary.
func checkInvariants(t *testing.T, k *Kernel) {
	t.Helper()
	queued := map[int]int{}
	timed := map[int]int{}
	for _, id := range k.ready { queued[id]++ }
	for i, v := range k.sleep {
		timed[v.id]++
		if v.index != i || v.when < k.Now() || k.tasks[v.id-1].timer != v { t.Fatal("stale timer", v) }
	}
	active := 0
	for _, task := range k.tasks {
		if task.State == Running { t.Fatalf("task retained slot: %+v", task.Task) }
		if !task.State.Terminal() { active++ }
		if (task.State == Ready) != (queued[task.ID] == 1) || queued[task.ID] > 1 { t.Fatal("queue", task.ID) }
		if (task.State == Sleeping) != (timed[task.ID] == 1) || timed[task.ID] > 1 { t.Fatal("timer", task.ID) }
		if task.State == Joining {
			child := k.tasks[task.Child-1]
			if child.Parent != task.ID || child.State.Terminal() { t.Fatal("orphan join", task.ID) }
		}
	}
	if active != k.Active() || active > k.capacity { t.Fatalf("active %d, reported %d", active, k.Active()) }
	last := map[int]State{}
	var tick int64
	for i, e := range k.Events() {
		prev := last[e.ID]
		valid := false
		switch prev {
		case "": valid = e.State == Ready
		case Ready: valid = e.State == Running || e.State == Canceled
		case Running: valid = e.State == Joining || e.State == Sleeping || e.State.Terminal()
		case Joining, Sleeping: valid = e.State == Ready || e.State == Canceled
		}
		if !valid || e.Seq != i+1 || e.Tick < tick { t.Fatalf("bad transition %s -> %+v", prev, e) }
		last[e.ID], tick = e.State, e.Tick
	}
	for _, task := range k.tasks {
		if last[task.ID] != task.State { t.Fatalf("journal mismatch: %+v", task.Task) }
	}
}

func TestFIFOAndTimerOrder(t *testing.T) {
	k := fresh(t, 3)
	for _, d := range []int{3, 1, 1} { submit(t, k, Program{Delay:d}) }
	if _, err := k.Submit(Program{}); !errors.Is(err, ErrFull) { t.Fatal(err) }
	if k.WakeNext() { t.Fatal("advanced ahead of ready work") }
	for range 3 { if !k.Step() { t.Fatal("no dispatch") } }
	if k.Step() || !k.WakeNext() || k.Now() != 1 { t.Fatal("first clock advance") }
	if !reflect.DeepEqual(k.ready, []int{2,3}) { t.Fatal(k.ready) }
	if k.WakeNext() { t.Fatal("skipped earlier runnable tasks") }
	if err := k.Run(context.Background()); err != nil { t.Fatal(err) }
	checkInvariants(t,k)
	if k.Now() != 3 || k.Active() != 0 || k.Step() || k.WakeNext() { t.Fatal("bad final clock/queue") }
}

func TestNestedJoinWithOneExecutor(t *testing.T) {
	for _, fail := range []bool{false,true} {
		k := fresh(t, MaxDepth+1)
		submit(t,k,Program{Depth:MaxDepth,Delay:4,Fail:fail})
		for i:=0; i<=MaxDepth; i++ {
			if !k.Step() { t.Fatal("dispatch blocked", i) }
			checkInvariants(t,k)
		}
		if k.Step() || !k.WakeNext() || k.Now()!=4 { t.Fatal("wait retained the only slot") }
		if err:=k.Run(context.Background()); err!=nil { t.Fatal(err) }
		for id:=1; id<=MaxDepth+1; id++ {
			got,_:=k.Task(id)
			if (fail && got.State!=Failed) || (!fail && got.State!=Done) { t.Fatal(got) }
		}
		checkInvariants(t,k)
	}
}

func TestCancellationAndAdmissionRecovery(t *testing.T) {
	k:=fresh(t,3)
	root:=submit(t,k,Program{Depth:1,Delay:7})
	sibling:=submit(t,k,Program{Delay:2})
	k.Step()
	k.Step()
	k.Step()
	checkInvariants(t,k)
	if !k.Cancel(root) || k.Cancel(root) || k.Cancel(-1) { t.Fatal("cancel is not idempotent") }
	third:=submit(t,k,Program{})
	if err:=k.Run(context.Background()); err!=nil { t.Fatal(err) }
	for id,want:=range map[int]State{root:Canceled,3:Canceled,sibling:Done,third:Done} {
		task,_:=k.Task(id)
		if task.State!=want { t.Fatal(task,want) }
	}
	if k.Now()!=2 { t.Fatal("canceled timer advanced clock") }
	checkInvariants(t,k)
}

func TestChildCancellationAndRejectedSpawn(t *testing.T) {
	k:=fresh(t,2)
	root:=submit(t,k,Program{Depth:1})
	k.Step()
	k.Cancel(2)
	k.Step()
	rec,_:=k.Task(root)
	if rec.Reason!="child-canceled" || rec.State!=Failed { t.Fatal(rec) }
	k=fresh(t,1)
	root=submit(t,k,Program{Depth:1})
	k.Step()
	rec,_=k.Task(root)
	if rec.Reason!=ErrFull.Error() || k.Count()!=1 || k.Active()!=0 { t.Fatal(rec) }
	checkInvariants(t,k)
}

func TestLimitsCancellationAndScale(t *testing.T) {
	for _,n:=range []int{0,MaxTasks+1} {
		if _,err:=New(n); !errors.Is(err,ErrInvalid) { t.Fatal(err) }
	}
	k:=fresh(t,MaxTasks)
	for _,p:=range []Program{{Depth:MaxDepth+1},{Depth:-1},{Delay:MaxDelay+1},{Delay:-1}} {
		if _,err:=k.Submit(p); !errors.Is(err,ErrInvalid) { t.Fatal(err) }
	}
	for range MaxTasks { submit(t,k,Program{Delay:1}) }
	if err:=k.Run(context.Background()); err!=nil { t.Fatal(err) }
	if _,err:=k.Submit(Program{}); !errors.Is(err,ErrLimit) { t.Fatal(err) }
	if k.Now()!=1 || k.Active()!=0 { t.Fatal("10k sleep/wake did not drain") }
	checkInvariants(t,k)
	k=fresh(t,3)
	submit(t,k,Program{Depth:1,Delay:1})
	submit(t,k,Program{})
	k.Step()
	ctx,cancel:=context.WithCancel(context.Background())
	cancel()
	if err:=k.Run(ctx); !errors.Is(err,context.Canceled) { t.Fatal(err) }
	checkInvariants(t,k)
	for _,r:=range k.tasks { if r.State!=Canceled { t.Fatal(r.Task) } }
}

func TestSeededOperationInterleavings(t *testing.T) {
	for seed:=int64(0); seed<24; seed++ {
		r:=rand.New(rand.NewSource(seed))
		k:=fresh(t,12)
		for range 125 {
			switch r.Intn(5) {
			case 0,1:
				_,err:=k.Submit(Program{Depth:r.Intn(4),Delay:r.Intn(4),Fail:r.Intn(4)==0})
				if err!=nil && !errors.Is(err,ErrFull) { t.Fatal(seed,err) }
			case 2: k.Step()
			case 3: k.WakeNext()
			case 4: k.Cancel(r.Intn(k.Count()+1))
			}
			checkInvariants(t,k)
		}
		if err:=k.Run(context.Background()); err!=nil { t.Fatal(seed,err) }
		checkInvariants(t,k)
	}
}
