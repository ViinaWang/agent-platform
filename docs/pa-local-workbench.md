# Desktop local workbench

Launch the desktop binary with `--local-workbench`; `--workbench` remains a
synthetic fixture. Enter a trusted absolute local workspace directory and
choose it explicitly. Browse folders or search the chosen root for a
case-sensitive literal (outer whitespace is removed in this UI). A result
may be truncated, and a listed file is only a candidate for bounded text
reading. Select a line to read it again, display the local excerpt, and
record the digest of the entire validated source file in memory.

Selection alone has no effect on a review. To attach the selected excerpt,
open **Review selected evidence**, then click **Attach selected evidence**.
Choose the existing target
text file and a dedicated private external state directory. Supply the exact
replacement yourself. **Preview** shows the old and new text without changing
the target. **Approve** records a decision but still leaves the target
unchanged. Only the separate **Apply** action can write that exact replacement.

The source is checked again for approval and Apply, including lines outside
the visible excerpt. The target has its own stale-file check. A refusal is
not retried automatically. If you choose the source file itself as the target,
a successful Apply invalidates the previous capture. Freshness checks are
observations, not a lock against concurrent edits. The local journal records
review state, not the excerpt, its path, or its digest; nothing is sent to a
provider or added to a conversation. Existing session, selected-file review
and CLI modes remain separate.
