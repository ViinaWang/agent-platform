# Host-scoped README workflow

This package is a small host component, not an editor exposed to a model. A single host owns a workspace and a dedicated, private state directory on a trusted local filesystem. The only operation is replacement of an existing regular UTF-8 `README.md` at the root (at most 256 KiB, no NUL). It cannot create arbitrary files for a model, execute commands or access the network.

1. Open both existing directories. Do not give the provider the workspace handle.
2. `Prepare(runID, frame, "README.md", replacement)` snapshots the reviewed version. Render `Before()` and `After()` as inert text (escape terminal controls, markup and invisible directional controls), together with `Path()` and `Version()`. A frontend may compute its own diff.
3. Only the trusted host may call `Decide(p, true/false)` after an explicit human choice. No file changes on approval or rejection. Dismissing the prompt means no decision, not approval.
4. For an approved operation, the host may separately call `Apply(p)`. Exclusive markers bind the stable frame identity to the workspace, action, target, old digest and new digest. Stale, denied, mismatched, repeated or unresolved requests do not authorize another write.
5. After restart, `Status(runID, frame)` distinguishes pending, rejected, approved-without-intent, stale, applied and uncertain. Never replay uncertain edits. Inspect the visible file and journal; if another edit is needed, obtain a fresh review under a fresh identity. No background reconciliation mutates files. A fresh identity is a new user-authorized operation, not an automatic replay.

## Persistence and scope

The additive file journal uses exclusive marker creation and file sync. It handles host process restarts on a trusted local disk, not a sudden power loss, a tampered journal, competing noncooperating workspace owners, network shares or arbitrary container mounts. It is an initial adapter, not a SQLite migration. Text bodies are not retained in the journal. Store the private state on the user's own protected filesystem, outside the workspace. Do not share one directory across projects. Reads and writes are bounded; a staged sibling can remain after a process dies.

The runner does not yet call this component on this standalone branch. Keep the approval boundary in host/UI code. Apply stages the new content, preserves ordinary permission bits, rechecks the original and then renames. This is not a platform-independent compare-and-swap against external writers: do not use with simultaneous external changes between recheck and rename. Do not enable mutation for untrusted shared directories, or where ownership, ACLs, extended attributes, or other file metadata must be preserved. Those deployments need a separate policy and filesystem-specific review. Host decisions bind the reviewed bytes, not an editing history.
