# Disposable PA workspace review demo

This is an integration test workflow and not a day-to-day editor. It uses only a fixed synthetic proposal on an marker-paired pair of disposable directories. The command never accepts a provider endpoint, arbitrary replacement text, executable tool, or API key. Existing terminal-stream behavior is unchanged without the workspace flag.

1. Create two **empty, existing, disjoint directories** on a trusted local disk, one for a workspace and one for private state. Do not use a real checkout, a shared folder, or an existing state directory.
2. Run `pa -workspace-demo=init -workspace=ABSOLUTE_WORKSPACE -state=ABSOLUTE_STATE` to create a synthetic README and pair the directories.
3. Use the same directory flags and a fresh `-run-id` with `-workspace-demo=preview`. Read the exact before and after JSON strings. Take the returned `version`.
4. With the same directories, ID, and `-expect-version`, use `approve` or `reject`. Neither changes the README. Only a separate `apply`, with the same reviewed version and a matching stored approval, can replace it.
5. Run `status` with the directories and run ID to inspect the recorded state. A digest reports present bytes, not proof that an uncertain action executed. Never blindly retry `uncertain`: inspect the file and journal, and obtain a new review with a new run ID if a further edit is needed. No source data is sent off the machine.

The demo returns one JSON result on a normal operation, including the recorded state. Exit codes: 0 for successful commands or status retrieval, 2 for bad flags, 3 for refused actions (e.g. stale, rejected, no approval or already applied), 1 for unexpected I/O or invalid fixture, and 130 for cooperative cancellation. A version is a precondition, not authorization.

The prototype uses the file-backed workspace journal. It is not SQLite, not a distributed sandbox, and does not promise recovery from power failure or atomic compare-and-swap against a concurrent noncooperating writer. GitHub Actions hosts the build/test process on Windows, macOS and Linux; this is not a request for hands-on testing.
