# PA run history (synthetic mode)

This is an opt-in metadata ledger. It is separate from the README approval journal and cannot approve, execute, or resume any prior model or tool action. It does not persist or export provider identifiers, prompts, replies, tool arguments, diagnostics, files, paths, secrets, or source text. A per-store integer identifies a run, and a host-chosen positive integer labels its session. Session scoping selects records; it is not multi-tenant authentication.

Use a **private, host-selected, local** directory with no database in it. Examples use `./pa` for the built executable; supply an absolute path for your platform:

```
./pa history init -state "/absolute/private/history"
./pa history fixture -state "/absolute/private/history" -session 7
./pa history list -state "/absolute/private/history" -session 7 -limit 25
./pa history status -state "/absolute/private/history" -session 7 -run 1
./pa history read -state "/absolute/private/history" -session 7 -run 1 -limit 2
./pa history read -state "/absolute/private/history" -session 7 -run 1 -after 2 -limit 2
```

`fixture` runs the existing deterministic scripted provider with no tools, then returns the resulting run metadata. Each emitted event is stored as a fixed kind and sequence only. The initial run and its first event commit together, and subsequent metadata events commit in order. If a process stops early, the saved prefix remains `incomplete`. Opening or reading it never calls a provider or replays work.

Run listing is by increasing run ID within the selected session. Event reading is by increasing sequence within the selected run. Save `next_cursor` and pass it as `-after` to continue. Cursors are exclusive and scoped to that same query; listing and reading the same stored prefix remain deterministic across process restarts. New records may appear after a prior cursor. Read snapshots are per call, not shared across pages. Page size is bounded to 100. Event streams are capped at 10,000 entries; semantic validation scans the bounded run and this prototype has no history pruning or cloud sync.

The store detects unsupported schemas, invalid data and database damage rather than auto-creating new state on read. If initialization is interrupted, inspect the directory rather than treating leftovers as a usable store. Keep it separate from the demo's approval state, outside workspaces, and protected by the host account's own directory permissions. This is not an encryption boundary, an audit record for untrusted writers, or a guarantee against all power-loss scenarios.
