# AOR-1: deterministic local step runtime

The original `aor -tasks=N` demo retains its JSONL event format. A separate
`aor runtime` command exercises the new kernel and prints one JSON summary:

    aor runtime -workload=join -tasks=4 -capacity=8
    aor runtime -workload=fault -tasks=4 -capacity=8 -seed=7
    aor runtime -workload=sleep -tasks=10000 -capacity=10000
    aor runtime -workload=join -cancel-after=2

**Execution.** One owner calls Submit, Step, WakeNext, Cancel or Run serially.
Step dispatches one ready record FIFO, releasing the single execution slot on
sleep or join. WakeNext advances virtual time only when ready work is drained;
equal-deadline timers resume in registration order. No goroutine, wall-clock
timer, real provider, tool, subprocess or network request backs a task.
The CLI uses fixed workloads; it does not interpret scripts or model output.

**Admission and outcomes.** Capacity counts all nonterminal records, including
parents waiting on live children. Submit rejects overload without allocating an
ID. A spawn that cannot be admitted fails its parent instead of consuming an
execution slot indefinitely. A joined child that fails or is independently
canceled fails its parent. Cancel on a parent cancels its live descendants.
Repeated cancel is a no-op; the last transition of each finished task is its
only terminal event. CancelAll preserves prior terminal states. Run observes
context cancellation between steps and cleans up timers and the ready queue.

**Workloads and limits.** Sleep submits delayed leaves. Join adds one child per
root. Fault marks one root's leaf to fail (root ID = 1 + seed modulo roots);
its parent observes and propagates that failure. The reported fault_root denotes
the selected root even if admission or cancellation prevents dispatch to the leaf.
The report counts roots and descendants; exit 0 means the simulation finished,
not that every simulated task succeeded. Exit 2 means invalid input, 130 means
canceled after a complete step boundary, and 1 means a runtime or output error.

Maximum records per kernel lifetime: 10,000, including retained terminal
records. Maximum live records is configurable within this bound. Maximum child
chain depth is 8 and maximum leaf delay is 1,000 logical ticks. Logical time is
not elapsed time. The CI 10,000-task drain and randomized interleaving tests
exercise correctness only, not throughput, latency or production isolation.
A real worker pool and cross-node execution are out of scope.

## Offline checkpoint and restart

    aor checkpoint save -file /path/to/new/checkpoint.json -after 2
    aor checkpoint resume -file /path/to/new/checkpoint.json

This sample uses one parent and one sleeping child. Save supports the five
dispatch boundaries (0 to 4); at boundary 2 the parent is joining and the
child is sleeping. Resume reads the checkpoint without changing it and
prints a deterministic final summary. A checkpoint can be resumed repeatedly;
each resume produces the same result and does not append to the saved file.

The kernel's v1 checkpoint stores a bounded append-only operation history
and SHA-256 payload checksum. Restore rejects unknown versions, malformed
data, checksum mismatch and impossible transitions. It reconstructs task IDs,
event sequence numbers, live tasks, queue order, timers and virtual time,
then continues at the next dispatch. Replay reconstructs in-memory transitions
only; it does not rerun external effects or promise exactly-once delivery.
The checksum detects corruption, not untrusted authorship. Restore only
trusted checkpoint files.

The executable syncs a sibling temporary file and publishes it with an
atomic, no-overwrite hard link; the destination filesystem must support
hard links. Use an explicit path in a trusted directory. The implementation
covers process restarts, not sudden power-loss guarantees for the parent
directory entry or recovery of progress since the last save. Snapshot format
and replay semantics are coupled to the version and require deliberate
migration if future changes alter task or clock behavior.

