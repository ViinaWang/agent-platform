# Deterministic AOR workload reports

    aor load-report -scenario wait -tasks 100
    aor load-report -scenario overload -tasks 1000
    aor load-report -scenario cancel -tasks 10000

Every scenario supports 100, 1,000 or 10,000 requests. All tasks are fixed,
synthetic leaf programs. No user program, model, tool, subprocess or network
request is run by the workload.

* **wait** admits the entire burst, then drains it with FIFO first dispatches
  and a virtual timer per task. Delays cycle through 1, 2 and 3 ticks.
* **overload** has live capacity set to one tenth of the burst. When a request
  hits capacity, the current batch drains and the same request retries.
  There are 9 rejected attempts and retry admissions, with no dropped or
  duplicated logical requests.
* **cancel** gives half the tasks a one-tick delay and half a two-tick delay.
  After the first half completes, it cancels the other half while timers are
  still pending. A successful simulated cancellation returns a report and
  exit 0. If actual cancellation is observed before output begins, the command
  returns exit 130 without a report. An output write already in progress is not
  reversible.

The command emits one JSON object, version 1. Admission attempts reconcile as
admitted + backpressure retries, and admitted tasks settle as completed +
canceled + failed. The probe checks task IDs and first-dispatch FIFO using the
kernel's event history. `trace_sha256` is the digest of a trace encoded as
newline-terminated JSON objects with `seq`, `tick`, `id`, `state`, and `reason`
in that order. The trace is hashed in process, not printed. Identical runs
produce identical reports. The report has no wall-clock or machine-dependent
fields. A virtual tick is not a unit of elapsed time, and the workload does not
claim throughput, scheduler latency, or a production SLA.
