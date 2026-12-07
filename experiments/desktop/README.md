# PA-3: optional native desktop spike

This is a Go-only MyGo native window, not the eventual chat client. It has no web
frontend and does not start a browser or connect to a model. A fixed fixture
streams short Unicode deltas, stops at an explicit approval, then finishes,
declines, or cancels. The scratch input is never transmitted or persisted.
Buttons decide only what this local fixture shows; they confer no tool permission.
The production runner and protocol do not import the desktop module.

The window owns the session on its UI thread; one delayed invalidation drives
one delta without polling while idle or waiting. A late tick cannot mutate a
terminal result. The transcript retains only its last 512 Unicode code points
(a grapheme can straddle the boundary). This is a bounded preview, not an
archive. The renderer does not promise to preserve all text in a long session.

## Evidence and limitations

The desktop workflow builds an unsigned binary on Windows, Linux and macOS,
tests the session reducer plus a 100,000-chunk ring fixture, and operates the
rendered Start, Allow once, Decline and Cancel controls through MyGo's in-memory
UI tester. On Linux a separate Xvfb step checks that the actual binary maps its
window on a virtual X11 display. A mapped window is not a GPU rendering or visual
quality test. Physical OS window launch, real Chinese IME
composition/candidate placement, accessibility with assistive technology,
long-stream frame pacing, installers, code signing and packaging are unverified.
The fake clock checks ordering, not responsiveness. The workflow artifacts are
per-OS raw binaries and logs, not installable packages.

[Upstream MyGo native UI at v0.11.1](https://github.com/egoist/mygo/blob/v0.11.1/docs/ui/README.md)
uses a GPU-rendered Go view, not a WebView. Its Go 1.27.3 minimum is isolated
from the root Go 1.26 toolchain by this nested module. On Linux the native app
requires a graphical session with GTK 3 and a working graphics backend. If
native UI or the desktop prerequisites are unavailable, the root `cmd/pa`
CLI remains independent. Do not make the desktop a requirement for headless CI.
