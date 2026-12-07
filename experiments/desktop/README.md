# PA desktop review prototype

A native MyGo window drives the headless PA runner with an injected scripted
provider and a fixed, in-process synthetic approval host. No shell commands,
workspace directory, network client, model endpoint, credentials, local state
or file-write API are exposed. Scratch input is not sent or persisted.

When the runner reaches the synthetic proposal, the host supplies the
immutable before/after values, a fixed README target, and a digest bound to
the run and frame. The UI renders the text inertly and returns the reviewed
snapshot's digest on explicit approve or decline. Older approvals cannot be
reused. An approved terminal label means only that the review was accepted;
there is no Apply control or write operation, and the view says so throughout.
The separate CLI workspace demo remains unchanged.

The desktop polls a one-slot producer bridge only while work can progress.
The runner waits during approval and cancellation unblocks it, even during
backpressure. The preview shows the latest 512 Unicode code points and
indicates when earlier text is discarded. It is not a transcript archive.
The optional desktop module uses the same checkout's PA runner via a local
module replacement; the root module does not import the desktop or MyGo.

## Optional local workspace review

Choose **Workspace review** from the idle simulation. Type absolute paths
for an already initialized PA demo workspace and its disjoint private state
folder. Select the same state backend used at initialization (files or
SQLite). The desktop never initializes folders, scans a checkout, persists
your selection, or runs commands. Use only local, trusted demo folders.
Windows UNC/device prefixes are refused; the app does not attempt to identify
network mounts on Unix.

- **Preview README** shows the fixed original and replacement values as
  literal text, together with the paired paths and a copyable run ID.
  Text larger than 4096 bytes is not offered for approval.
- **Approve review** records the digest-bound decision without writing
  README. **Apply to README** is a separate click and becomes unavailable
  after the attempt. The host rechecks the reviewed bytes before writing.
- **Check recorded status** accepts an exact run ID for the same initialized
  pair. It is read-only, even when status is approved or uncertain. An
  uncertain result is never replayed. Inspect the file and journal manually.

The host checks the marker pairing and canonical workspace location and uses
the existing journal/tool semantics; this is not transaction isolation from
a concurrent noncooperating writer. See [workspace review](../../docs/pa-workspace-demo.md).

## Read-only sessions prototype

Start the desktop binary with `--sessions` to open the separate sessions
panel. Without that flag the ordinary simulation and explicit approval
controls are unchanged. This slice uses a local, immutable mock reader;
it is not yet wired to a real session database, a provider or a workspace.
Reopening pulls the committed fixture again rather than restoring UI state.

- Switch between the two sample sessions and reopen the saved turns.
  The view distinguishes previously saved text, a read result, and a
  historical approval reference. None is an actionable tool or approval.
- Start the mock preview and finish or interrupt it. Neither action saves
  it as a turn. Switching or reopening discards the preview, and late
  replies from other sessions cannot change the current history.
- The view pages bounded history and renders CJK as plain text. Individual
  stored messages over 768 Unicode code points show an explicit clipping
  marker; the live preview retains only its last 512 code points.
  Control and bidi formatting characters are escaped; markup is inert.

Headless UI tests assert the actual CJK strings, read-result label, and
saved/transient separation. Linux Xvfb separately clicks through the native
fixture using English labels. This does not test fonts, native Chinese IME,
real database persistence or Windows/macOS GUI interaction.

## Read-only workbench prototype

The `--workbench` switch opens the separate browse/search view.
This branch injects a deterministic source, not a workspace reader.
The screen shows the synthetic absolute path it accepts. Choosing it never
opens your filesystem. Production wiring should implement the same
`internal/workbench.Source` boundary with the local host.

1. Type the displayed root and click **Choose root**. Draft edits do not
   change the active root. **Browse root** and **Open folder** show a bounded
   directory view. **Search root** matches text in the selected scope.
2. Results show a relative path, a 1-based line for search hits, and separate
   truncation markers for the list and abbreviated snippets. **Cancel
   request** drops late results; selecting a different root resets the view.
3. **Select evidence** explicitly requests the exact displayed line and
   validates its root, relative path, range and source SHA-256. A browsed
   file can select its first line. The result is inert text in this window,
   not an attachment, permission, approval or model input. A truncated
   search snippet is not substituted for the captured excerpt.

Pages are capped at eight rows, snippets at 160 Unicode code points, and
complete local excerpts at 8 KiB. Path and event-generation checks reject
late or wrong-scope results. Linux Xvfb uses synthetic text to exercise
root selection, browsing, searching, truncation, evidence choice and
cancellation. The test term `loading-fixture` waits until canceled, so
that case doesn't depend on runner speed. Windows/macOS run headless
view tests and build the binary, not the native GUI. Existing default,
session and file-review modes are unchanged.

## Linked-review fixture

`--workbench-review-fixture` exercises the desktop flow without any actual
workspace write or persisted review. It uses the same mock selected-root
workbench: enter the displayed root, browse or search, and select a line.
**Review selected evidence** then opens a separate panel. It does not attach
the selection automatically. **Attach selected evidence** links the exact
current selection inside this process, then you can type the target path,
private state path and human draft. The fixture accepts the synthetic target
`docs/review-target.md`. An actual host must independently validate paths
and use a private state folder outside the workspace.

**Preview exact workbench change** shows inert before/after text.
**Approve workbench draft** never changes the target. A separate **Apply exact
workbench draft** uses only the frozen reference and draft; the button is
not exposed after refusal, stale evidence/target, or an uncertain result.
The excerpt is not sent or saved. The fixture simulates the host's state in
memory, including deterministic stale-target and stale-evidence variants.
Existing file, session, and read-only workbench modes are unchanged.

Headless tests verify approval leaves the simulated target unchanged,
one-shot Apply, exact attachments and stale denial. Linux additionally
uses AT-SPI to drive the native fixture controls. This fixture does not claim native Windows/macOS interaction.

## Local evidence-linked review

In `--local-workbench` the same review controls use the actual bounded
workspace host. Browse and capture do not write. The **Attach selected
evidence** button rechecks the exact selected source against the opaque
in-memory descriptor. Subsequent actions recheck it again. The user selects
the existing target file within the active root, an external private state
folder, and the exact human draft. Only an explicit preview can initialize
an empty state folder, and only the separate **Apply exact workbench draft**
can change file bytes after a valid explicit approval. A changed file, even
on a line outside the selected excerpt, can invalidate approval's evidence
and deny Apply. No excerpt is persisted or sent. If the evidence file is
also the chosen target, a successful Apply invalidates that old selection.

The Linux native disposable-file test checks exact one-line capture,
no state files on capture/attachment, no file change during preview/approval,
exact human draft bytes after separate Apply, and refusal if a non-excerpt
source line changes after approval. Windows/macOS verification is build and
headless tests only, not native clicks.

## Session send review fixture

`--session-send-fixture` opens a separate, offline window over a small
in-memory session fixture. The displayed HTTPS endpoint uses the reserved
`.invalid` domain and is never contacted. There is no credential input,
configuration write, tool access, or workspace attachment.

1. Choose a fixture session, then a contiguous range of saved pairs or
   explicitly **Send without saved history**. Enter the new prompt.
2. **Preview exact send** displays the trusted endpoint/model, complete
   selected history roles and text, and the exact new prompt. The view
   refuses incomplete or oversized reviews instead of clipping them
   (up to eight saved pairs and 32 KiB of combined text).
3. **Confirm this send** consumes that one preview. Streaming text is
   explicitly unsaved. Only a complete bounded answer exposes **Commit
   completed turn**. A separately confirmed commit adds one turn to
   fixture memory, visible when reopening the session in the same window.
   It is not saved to disk. Cancellation, stale/failed results and
   uncertain outcomes do not expose retry or auto-commit controls.

Tests use the offline fixture on all three platforms. Linux native
AT-SPI tests drive complete, cancelled and stale cases without a model
endpoint or user data. This is not a live transport or native IME test;
existing session, workbench and approval windows are unchanged.

## Named local session provider

The combined build adds a distinct opt-in launch, `--local-session-provider`,
for one already-created local session and a trusted exact HTTPS Chat
Completions endpoint/model supplied at launch. See the combined CLI help
for launch flags. Merely opening the window reads the selected session's
revision, not credentials or the provider. No history is selected
implicitly. Review the complete roles, texts, new prompt and exact route
before the **Confirm this send** control at the end of the review.

A confirmed send streams text without writing a turn. Only a complete
response enables **Commit completed turn**, which saves that one pair
under its operation ID after a revision check. If commit is unconfirmed,
inspect the displayed operation ID locally before taking a new action;
do not resend or retry to recover it. Cancellation cannot retract a
request already received by the provider. The desktop exposes no token
input and does not store credentials or attach workspace evidence/tools.

The separate `--session-send-fixture` remains offline. Only the combined
branch runs the live Linux AT-SPI fixture: disposable SQLite, exact
synthetic payload, normal HTTPS certificate validation against an ephemeral
CA trusted for the child process only, and no real endpoint or key.
Windows/macOS build and headless results are not native interaction tests.

## Offline Home

The combined app starts without arguments in **Offline Home**. The Home
screen does not open a directory, read credentials or start a provider.
Open **Sessions** to explicitly open or initialize an existing empty
private folder before creating or selecting a local session. From a
selected session only, **Provider review** offers an explicit route setup;
that does not connect or send a prompt. The confirmed send and the separate
commit remain in the existing provider panel.

**Workspace** uses a locally selected root for browsing, literal search
and selecting bounded evidence. **Reviews** from the navigation is
status-only. Approval and Apply controls are present only in an explicitly
linked review opened from selected Workspace evidence, with the existing
exact preview/approval rules. Navigating away from a dirty draft offers
an explicit discard or **Keep editing**, and cancelling an in-flight read
or send waits for teardown. A write has no cancel/retry button; unconfirmed
results display reconciliation guidance.

The previous standalone simulation is available as `--review-fixture`.
Existing development flags remain separate. Linux native Home CI runs
only on the combined branch against disposable local sessions/files.
Headless Home tests cover the renderer, discard, cancel and recovery
without opening a real workspace or provider.

## Verification and limits

- Windows, Linux and macOS: unsigned build, host-bridge tests, in-memory
  UI interaction and bounded preview tests. Local fixture tests cover both
  backends, paths with spaces and Unicode, rejected/stale/uncertain status,
  refused pairs and repeated actions.
- Linux: bridge race detector. Three fresh app processes under GitHub-hosted
  Xvfb exercise native approval, decline and cancellation. Each test clicks
  actual rendered controls and checks visible outcomes. A fourth disposable
  fixture enters both paths, approves without changing the file, and then
  applies explicitly. Screenshots are
  window-only and contain synthetic text.
- Not verified: real Windows/macOS desktop interaction, Wayland, Chinese IME
  composition, accessibility, physical GPU frame pacing, signing or packaging.

[MyGo native UI](https://github.com/egoist/mygo/blob/v0.11.1/docs/ui/README.md)
requires Go 1.27.3 and uses no WebView in the desktop prototype. The root
headless CLI is the fallback and remains on its own toolchain. The Linux
native app needs GTK 3 and a graphical session.
