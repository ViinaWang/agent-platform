# Point description of a local session

`Client.Describe(ctx, id)` gives the trusted local host only the selected session's ID and exact current committed revision, including revision zero for an empty session. It does not read turn text, list sessions, inspect a model configuration or authorize a send, write or retry. A consumer should choose the existing private state directory and a session ID explicitly. The existing session store's SQLite schema and integrity checks are retained on open; this operation adds no directory or session discovery and no additional transcript scan.

Unknown ID in an available valid database is `sessionstore.ErrNotFound`. A missing or unusable state location gives `sessionstore.ErrUnavailable`, not a claim that the ID does not exist. Invalid IDs and corrupt or unsupported database state are refused using sanitized sentinel errors. Caller cancellation/deadline is preserved. A failed call returns no session data. Describe never initializes, imports or repairs conversation state.

The result is an observation, not a reservation of that revision or a durable database-instance identity. Keep the selected state directory private during the workflow and use the existing expected-revision check for a separate explicit commit.
