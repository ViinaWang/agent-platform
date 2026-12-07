# Agent Platform

Two standalone Go commands in one module. This is M0 engineering scaffolding, not an installable agent product.

- **PA (Personal Agent)** executes a seeded mock script and streams versioned run events. No model, API key, network, shell, workspace edits, or storage.
- **AOR (Agent Operating Runtime)** runs a bounded single-slot wait/wake exercise independently. No persistence, real workers, distributed protocol, or performance claim.

GitHub Actions is the build and test environment. In a successful [CI run](https://github.com/ViinaWang/agent-platform/actions/workflows/ci.yml), each platform artifact contains the two same executables tested by the black-box suite and its test evidence. Do not treat M0 artifacts as production builds.

## Executable behavior

`pa -seed=7` emits JSON Lines to stdout. Run events use version 1, `run_id`, a one-based contiguous `seq`, `kind`, and text only on deltas or failure. A stream starts once and ends once unless the output sink is broken. `-cancel-after=1` exercises deterministic cancellation; 0 cancels before content, -1 disables, and cancellation wins if requested while emitting the last delta. An interrupt requests cooperative cancellation. Exit status: 0 completion, 130 canceled, 2 bad arguments, 1 other error.

`aor -tasks=2` prints task IDs and scheduler transitions as JSON Lines. It runs the first pass FIFO, moves each task off the slot while waiting, wakes tasks FIFO, then runs them to completion. `-tasks` accepts 1 to 10,000. Exit status: 0 completion, 130 interrupted, 2 bad arguments, 1 other error. The AOR trace is diagnostic output, not the shared run-event schema.

[Implementation boundaries and verification](docs/foundation.md)
