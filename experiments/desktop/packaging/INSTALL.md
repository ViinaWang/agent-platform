# PA Desktop development archive

This is a raw development archive from GitHub Actions, not an installer or a
supported release. It contains the native desktop app and the headless PA CLI
built from the same source commit. Without a mode flag the desktop starts at
**Offline Home**. It does not open session state, read a workspace or connect a
model at startup. The old simulation is the explicit `--review-fixture` mode.

1. Select the archive for your OS and CPU (`amd64` = x86-64, `arm64` = AArch64).
   Match its SHA-256 against the adjacent `.sha256` from the same Actions run.
   On macOS or Linux use `shasum -a 256 -c <checksum file>`; in PowerShell use
   `Get-FileHash <archive> -Algorithm SHA256` and compare the digest.
2. Extract to a new directory before launching. Keep `BUILD.json`,
   `DEPENDENCIES.txt`, `CLI-DEPENDENCIES.txt` and `LICENSES/` for provenance and
   third-party notices. The headless CLI is `bin/pa` (`bin/pa.exe` on Windows).

| Package | Start | Runtime expectations |
| --- | --- | --- |
| Windows ZIP | Open `pa-desktop.exe` from the extracted folder. | Windows 10/11. No WebView2 dependency for the native view. |
| macOS ZIP | Open `PA Desktop.app` from the extracted folder. | [macOS 13 Ventura or later](https://go.dev/doc/go1.27#darwin). No installer or updater. |
| Linux TGZ | Run `./pa-desktop` from the extracted folder. | Graphical session, GTK 3 and the graphics libraries supplied by your distro. No WebKitGTK dependency for the native view. |

Packages are not Developer ID / Authenticode signed or notarized, and system
security controls may restrict launching. A checksum detects corruption; it
is not a signature or publisher identity proof. Run only builds from a
trusted source, and do not weaken system-wide security settings.

From Home, open or initialize a deliberately selected private local session
folder. Workspace browsing also requires a selected local root. Ordinary
Reviews is status-only. In an explicitly linked review, approval does not
write; a separate Apply revalidates the reviewed change. Inspect uncertain
outcomes instead of retrying them.

The opt-in named-session provider mode is separate from startup. It first
reviews the exact route, prompt and selected saved history. Confirming a send
does not save the completed answer; committing the turn is separate.

The package CI downloads the archive from its own build jobs and verifies
its digest, payload, source commit, run provenance and both executables
before exercising the extracted app and CLI. On the native-session-gates
branch, Windows UI Automation and macOS Accessibility must both prove
explicit private setup, an unsaved draft at revision zero, an exact
mock-only commit, and a fresh-process reopen. macOS also checks Keep editing
and Discard through native controls. A missing interactive desktop or native
authorization is not passing evidence; the test never changes permissions
or signing. Linux keeps its full Home and linked-review flow and a private
loopback TLS fixture, not a real provider account.

These checks cover the hosted runner fixtures only: they do not validate
customer deployment, signing, updates, keyboard/IME quality or every
native feature/CPU target.

This is not an architecture compatibility matrix. See [the source project](
https://github.com/ViinaWang/agent-platform) for the CLI, current scope and
test evidence.
