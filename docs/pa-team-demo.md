# Local read-only team fixture

`pa tree -roles=structure,copy -max-children=2 -budget=2` runs two fixed workers on independent synthetic snippets. Its one JSON result is a parent-visible completed tree, not a live event stream. Role order in the input cannot change the ordered aggregate. One authorized role can report a partial result but cannot produce a draft.

The host must explicitly select allowlisted roles. One unit per child is reserved atomically before any launch. These are synthetic work units, not model tokens, currency, or external quotas. A child has no spawn operation, local file or tool handle, sibling context, or model endpoint. Parent cancellation reaches both workers; an error, cancellation, or incomplete pair yields no draft.

On the disposable README workflow, `-team-draft` opts into the fixed two-worker review. Preview includes the tree and exact aggregate before approval. The candidate must still go through the existing host approval and separate apply; neither a worker nor its completion can write. The existing unapplied/approved/stale/uncertain checks still apply. No real models or user workspace are involved in CI.
