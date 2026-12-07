# Text-only saved-session provider core

The optional saved-session command works across platforms with a trusted
terminal and private local session directory. The desktop fixture remains
offline; it has no live endpoint or credential settings. The existing mock,
workspace evidence/review, and single-prompt command keep their behavior.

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

## Explicit terminal dialogue

Use an already-created saved session, its exact current revision, and an
endpoint you trust to receive the selected text. For example (replace these
placeholder values; no default provider is configured):

```sh
pa sessions provider -state=/absolute/private/sessions -session-id=YOUR_ID \
  -expected-revision=2 -first=1 -last=2 \
  -endpoint=https://your-trusted-host.example.invalid/v1/chat/completions \
  -model=YOUR_MODEL
```

Use `-no-history` in place of both `-first` and `-last` when you do not
want to send any saved messages. If the trusted endpoint needs a bearer token,
name an already supplied environment variable with `-token-env=YOUR_VAR`;
never put the token itself on the command line.

1. Enter one JSON string on its own line, for example `"Summarize this\nPlease be brief."`.
2. Read the exact `preview` JSON. If you approve the endpoint and full text,
   copy its exact `send …` confirmation on a new line. Otherwise stop.
3. Read the complete `completion` JSON. If you want to store that turn,
   copy its separate `commit …` confirmation on a new line. Stopping now
   leaves the saved session unchanged. If the commit result cannot be
   confirmed, use the displayed operation ID with `pa sessions -action=lookup`.

The JSON printed to stdout contains selected conversation text. Only run the
command in a terminal/output environment you trust; logging or redirecting
stdout can retain that text outside PA. Dialogue lines and previews are
bounded. A missing, wrong, or reused confirmation triggers no further action.
