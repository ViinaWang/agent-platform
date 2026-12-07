# PA-3: optional native desktop spike

This is a Go-only MyGo native window, not the eventual chat client. It has no web
frontend and does not start a browser or connect to a model. A fixed fixture
streams short Unicode deltas and stops at an explicit approval. On approval
it emits enough synthetic text to roll the preview; declining or canceling
ends the run without that text. The scratch input is never transmitted or
persisted.
Buttons decide only what this local fixture shows; they confer no tool permission.
The production runner and protocol do not import the desktop module.

The window owns the session on its UI thread; one delayed invalidation drives
one delta without polling while idle or waiting. A late tick cannot mutate a
terminal result. The transcript retains only its last 512 Unicode code points
(a grapheme can straddle the boundary). This is a bounded preview, not an
archive. The renderer displays a preview-limit label when it discards older text.

## Evidence and limitations

The desktop workflow builds an unsigned binary on Windows, Linux and macOS,
tests the session reducer plus a 100,000-chunk ring fixture, and operates the
rendered Start, Allow once, Decline and Cancel controls through MyGo's in-memory
UI tester.

Linux additionally launches three fresh fixture processes on a GitHub-hosted
virtual X11 display. The black-box test checks that each window maps, recognizes
the actual rendered English controls from a screenshot, clicks those controls
via X11, then recognizes the status, preview-limit label and expected terminal
transcript. Artifacts include screenshots cropped to each fixture window and
its process log. All content is synthetic.

| Check | Linux | Windows | macOS |
| --- | --- | --- | --- |
| Build unsigned binary; run reducer and in-memory UI control tests | CI | CI | CI |
| Map and click a real window; check visible text | CI (virtual X11) | Not tested | Not tested |
| Native input methods, compositor behavior, physical GPU and accessibility | Not tested | Not tested | Not tested |
| Signed package/installer | Not built or tested | Not built or tested | Not built or tested |

English screenshots do not prove Chinese IME composition, candidate placement,
click behavior with scaling, performance or frame pacing. The desktop shell
remains optional until those checks and packaging have actual coverage. A future
Windows/macOS test needs a reliable interactive session plus per-platform
permission and input-method setup; this workflow assumes neither.

[Upstream MyGo native UI at v0.11.1](https://github.com/egoist/mygo/blob/v0.11.1/docs/ui/README.md)
uses a GPU-rendered Go view, not a WebView. Its Go 1.27.3 minimum is isolated
from the root Go 1.26 toolchain by this nested module. On Linux the native app
requires a graphical session with GTK 3 and a working graphics backend. If
native UI or the desktop prerequisites are unavailable, the root `cmd/pa`
CLI remains independent. Do not make the desktop a requirement for headless CI.
