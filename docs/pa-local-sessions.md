# Explicit local conversation sessions

The opt-in `pa sessions` command and `--local-sessions` desktop mode use a private local SQLite directory. There is no model transport, tool routing, workspace import, or automatic restart. The old `--sessions` fixture, approval workflows and provider opt-in are unchanged.

- Select an existing private local directory. Initialization is explicit and requires it to be empty. An interrupted first initialization can leave an incomplete database: no path is deleted or repaired automatically. Inspect it separately or deliberately select a fresh empty private directory. Do not use a shared, network-mounted or untrusted directory.
- Create and list explicit sessions, and read committed turns by revision. The desktop renders bounded, inert plain text. The CLI can inspect a previously generated opaque operation ID with a read-only lookup.
- `pa sessions -action=commit-mock` needs `-use-mock`, `-message-stdin`, an explicit session ID, stable operation ID and expected revision (including an explicit 0). It commits the exact bounded user text and a visibly marked fixed fixture reply. The desktop likewise commits only on the separate labeled mock action. An unsent draft is cleared when selecting a different session, never carried across. Nothing is saved just by opening history or running the older fake preview.
- Exact replay of an already committed local operation returns the same turn; conflicting text or a stale new operation is refused. An unknown commit must be inspected, not blindly retried. No actual model inference or external effect can be inferred from a history row.

The current store is completed local turn history, not durable continuation of a running agent. Private user text is intentionally stored; no API keys or raw provider results are supplied to these routes. Scoped workspace read/search is present as a separate audited host library, with no session, model or CLI routing in this slice.

GitHub Actions uses disposable fixtures only. No production release, user-workspace checks or live provider calls.
