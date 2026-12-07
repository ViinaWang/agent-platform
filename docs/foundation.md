# M0 boundaries and follow-up contracts

The two tracks proceed in parallel. PA receives primary implementation capacity; AOR never gates a PA release. Keep one root Go module and no cross-imports between the two application trees. `internal/contract` is an experimental event vocabulary, not a public SDK or a complete Agent Protocol. It does not represent model calls, payments, external actions, or global event order. Use versioned fixtures when changing its shape.

| Workstream | Owns | Next acceptance gate |
|---|---|---|
| Integration | Root module, contract, contract fixtures, workflow and integration decisions | Both commands build independently; preserve version/sequence/terminal tests and document incompatible changes. |
| PA runtime | `cmd/pa`, `internal/pa/run` | Add deterministic provider failure and incremental streaming. Only synthetic work; transport work uses fake HTTP fixtures and no real model call or credential. |
| PA workspace/policy/journal | Future `internal/pa/workspace`, `internal/pa/policy`, `internal/pa/journal` | Start read-only. Write only after a host-approved exact diff including snapshot identity; stale approval never overwrites user changes. Prove recovery after lost acknowledgement before enabling edits. |
| PA UI | Future `internal/pa/desktop` | Prototype presentation from fake events; CJK input, long output and packaging. No direct tool or DB access, GUI cannot block the headless path. |
| AOR | `cmd/aor` and `internal/aor` | Move from scripted transitions to an actual bounded queue. A one-slot parent that waits cannot deadlock a runnable child; admission, cancellation and deadlines are explicit. |
| Independent QA | `tests/blackbox` and future conformance fixtures | Add external behavior assertions from requirements and execute exact artifacts; own tests separately from feature authors. |

## Test strata

- Every eligible push or pull request: Go vet, white-box unit tests, coverage, command-specific builds, import-boundary check, and black-box execution of both binaries on GitHub-hosted Ubuntu, Windows and macOS. Ubuntu additionally runs the race detector.
- A weekly or manually triggered heavier job adds Linux fuzzing and reproducible in-memory workload probes at 100, 1,000 and 10,000 tasks. The scheduled/default-branch workflow will run only after the workflow exists on the default branch; `ci/heavy/*` pushes can opt in before that. The initial short run does not imply heavy-job results.
- Already injected: mock wait failure, sink failure in both paths, cancellation between transitions. Next: context cancellation during blocked delivery, fake HTTP error/partial body/cancel cases, disk-full and crash after recording intent or applying an approved diff. This list separates exercised cases from planned ones.
- SQLite is not implemented in M0. Future journal tests must show: no execution before approval, stale snapshot gate, and no blind repeat when a side effect outcome is unknown. Mark unknown explicitly and reconcile or request user input. Never claim exactly-once across external boundaries.
- Synthetic workload probes characterize the mock code path, not real concurrent agents, persistence, API latency, distributed correctness, or hardware performance. Record workload, environment and seed where used.
