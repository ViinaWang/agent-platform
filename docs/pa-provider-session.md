# Text-only saved-session provider core

This is an opt-in host library, not a new CLI or desktop mode on this branch.
The existing offline mock, workspace evidence/review, local sessions, and
single-prompt provider command keep their current behavior.

The host explicitly chooses a saved session and its current revision, a
contiguous range of up to eight user/assistant pairs (or explicit no history),
a new user message, and the exact trusted HTTPS endpoint/model. The preview
contains only those selected roles and text; it must be shown in full before
the host asks for a separate Send. Oversize input is refused, not truncated
or silently extended with more history. Input is at most 32 KiB of text in
total, and whitespace/CR/LF are preserved except that unsafe invisible
controls and invalid UTF-8 are refused. There are no tool, system-role,
workspace content, attachment, or evidence fields in the provider request.

Send consumes one in-process preview and one explicit matching grant. It
checks the session revision and exact selected content before contacting
the provider and again after a complete response. The trusted host may
supply a token only after those pre-send authorization checks; it is not
part of the preview or saved turn. The endpoint is explicit HTTPS with no
redirects or automatic provider retries. No result becomes committable
unless a bounded text response completed; partial, canceled, refused,
malformed, over-limit, and stale results are never committed. The provider
may still have received a request before cancellation or a connection
error, so do not assume no server-side processing or billing.

Commit is a second explicit local action. It verifies the same transcript
again and uses the existing revision compare-and-append for only the exact
user and assistant text. A conflicting revision does not append or resend.
If the local commit outcome is uncertain, inspect its operation ID through
the session store instead of replaying the request or reusing the completion.
The life of a preview/completion is the current process. As with existing
local session work, use a trusted private state directory and do not switch
or replace the database under an active host.

CI uses deterministic providers and a disposable loopback TLS server only.
This branch does not verify a real vendor, account, endpoint, or credential.
