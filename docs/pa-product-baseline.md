# Cumulative PA prototype

This baseline combines the fixed read-only team fixture and the opt-in SQLite approval journal. It still runs no real models, remote tools, or arbitrary workspace edits. It is not a production desktop application.

For the isolated README demo, initialize an empty paired workspace and state directory with `-state-backend=sqlite`, and use that same backend on every later command for the pair. Add `-team-draft` to preview/approve/apply to exercise the bounded team path. Preview exposes the single team draft before any decision. Approval and apply remain separate host actions. A fresh status process can recover the recorded outcome independently of the team; it does not replay uncertain effects. The marker-backed demo remains the default and is not silently migrated.

See [workspace review](pa-workspace-demo.md), [team fixture](pa-team-demo.md), and [SQLite state](pa-sqlite-state.md). Cross-platform verification belongs to GitHub Actions and uses disposable fixtures only.
