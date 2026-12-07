# Offline Desktop Home navigation contract (v1)

This branch adds a **pure navigation contract**, not a new default screen
yet. An idle Home holds no path, provider target, transcript, credential,
or tool/automation authority, and cannot start any read, send, or write.

The existing development flags remain available for their separate QA
flows, including `--local-sessions`, `--local-workbench`,
`--selected-file-review`, and explicitly configured
`--local-session-provider`; fixture modes remain offline.

## Composing the contract into the Desktop

- Going to **Sessions** or **Workspace** only reveals the relevant controls.
  Validate the explicitly chosen local setup, ask to discard a dirty draft
  when changing scope, and call `ResetScope` before trying a different path.
  Use a read lease for an explicit open, a write lease for an explicitly
  requested initialization, and the existing trusted local host for the
  actual effects. When a successful open returns through a matching, accepted
  `Finish`, bind that scope with `BindSessions` or `BindWorkspace`.
  A failed or cancelled open never restores the previous handle.
- A provider screen can open only from an explicitly selected saved session.
  Provider configuration, complete exact preview, consent, and separate
  commit still use the existing session-provider host; navigation never
  qualifies as authorization. Closing the child discards its handles and
  keeps only the already selected parent identity. Home clears it too.
- **Reviews** opened as a navigation destination only reads explicitly
  requested recorded status. A new review comes separately from the
  explicitly opened workspace using `OpenLinkedReview` and the existing
  file-review trust checks. No approval is inherited or replayed.
- Keep raw fields and opaque host handles outside the navigator. Treat a
  generation change as revoking scopes no longer in the snapshot and dropping
  prior drafts or replies. Never silently discard a dirty draft: the caller
  must first obtain the operator's discard decision.
- Allow one outstanding action per window. Disable navigation during a
  durable write. A read or send may request cancellation, but the screen
  remains busy until its exact lease finishes; ignore late read/send results.
  No restart is inferred. An interrupted or ambiguous write needs the
  original recorded status or operation ID; never claim a rollback just
  because a local wait was canceled.

The standalone gate is hosted platform unit/race testing only. It does not
verify a live Home UI, native transitions, installer, TLS service, or provider
traffic. A later cumulative UI branch must exercise actual transitions from
a no-argument launch in hosted native smoke without using customer data.
