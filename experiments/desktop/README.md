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

## Verification and limits

- Windows, Linux and macOS: unsigned build, host-bridge tests, in-memory
  UI interaction and bounded preview tests.
- Linux: bridge race detector. Three fresh app processes under GitHub-hosted
  Xvfb exercise native approval, decline and cancellation. Each test clicks
  actual rendered controls and checks visible outcomes; screenshots are
  window-only and contain synthetic text.
- Not verified: real Windows/macOS desktop interaction, Wayland, Chinese IME
  composition, accessibility, physical GPU frame pacing, signing or packaging.

[MyGo native UI](https://github.com/egoist/mygo/blob/v0.11.1/docs/ui/README.md)
requires Go 1.27.3 and uses no WebView in the desktop prototype. The root
headless CLI is the fallback and remains on its own toolchain. The Linux
native app needs GTK 3 and a graphical session.
