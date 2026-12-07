# Virtual worker leases and fencing

    aor lease-demo

This standalone, deterministic exercise uses three simulated worker slots and
four synthetic tasks. No real worker, tool, subprocess, network transport, or
clock is involved. The JSON v1 report shows which tasks were requeued, the old
and replacement epochs, rejected stale writes, and terminal outcomes.

A single owner advances the logical clock explicitly. An assignment grants a
ready task to an idle worker until the **exclusive** expiration tick. Expiry
releases the worker and appends the task to the ready queue; already-ready
work stays first, and expirations use deadline then task ID order. The task ID
does not change. Each accepted assignment increments the task's epoch.

Only the exact current, unexpired grant may complete a task. A canceled task
becomes terminal immediately; its old lease cannot write after cancellation.
A completed task also rejects duplicate completion. The grant is scoped to
this in-memory coordinator instance with an opaque issuer identity. Copying
its public fields or replaying it to a different coordinator cannot transfer
write authority. The grant is not serializable for later use. It is not
authentication, a durable
ownership claim, a fault-tolerant distributed service, or an exactly-once
guarantee for external effects. The phase does not integrate with the step
kernel or change the checkpoint format.

The coordinator bounds retained task records to 10,000 and logical ticks to
1,000,000. New tests cover FIFO including requeues, expiration ties, expiry
at the exact deadline, same-worker and cross-worker fencing, cancellation,
and deterministic interleavings. These are correctness checks, not performance
measurements or deployment guidance.
