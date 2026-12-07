# Opt-in PA text provider

Plain `pa`, workspace review, and team fixture commands remain deterministic and offline. A separate experimental `pa model` command can send one explicitly supplied stdin prompt only when the host provides all of:

- `-allow-send`, a trusted, exact `https://…/v1/chat/completions` endpoint, and a model ID;
- a nonempty UTF-8 stdin prompt (up to 32 KiB); and
- optionally `-token-env` naming one environment variable that already holds a bearer credential. No credential, proxy, source content, or environment data is discovered automatically.

The adapter sends one POST, one user message and one requested choice. No redirects are followed, TLS validation is not disabled, and there are no model-requested tools, automatic retries, conversation uploads, or background actions. Choose the endpoint yourself and do not include private material unless you intend to send it there. Provider output is untrusted text, written to the command's normal output stream rather than persisted. Diagnostics do not include response bodies, full endpoint URLs, prompts or bearer values; literal bearer echoes are also redacted across text chunks. This does not detect arbitrary unrelated or encoded sensitive data in generated output.

This is a narrow [Chat Completions](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create) implementation, not general provider compatibility. It asks for streaming plain text and `max_completion_tokens` (1–2,048; default 1,024), requires status 200 and `text/event-stream`, one index-0 choice, normal `stop` then `[DONE]`. It tolerates comments and LF/CRLF, accepts optional trailing usage metadata, and rejects unsupported output including tool calls, alternate finish reasons, oversized/truncated frames and ambiguous JSON. Raw and emitted text, framing, network body, and time are locally bounded; the requested token limit is not a guarantee about provider behavior or billing.

GitHub Actions uses only deterministic fake transports or loopback HTTPS test servers with invented credentials. No model endpoint or real API key has been used for verification. This opt-in is not part of the default demo or a request for hands-on testing.
