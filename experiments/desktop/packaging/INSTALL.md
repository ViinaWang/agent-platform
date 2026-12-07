# PA Desktop development archive

This is a raw development archive from GitHub Actions, not an installer or a
supported release. It contains the native desktop app and the headless PA CLI
built from the same source commit. Without a mode flag the desktop opens its
offline simulation; it does not connect a model or read a workspace at startup.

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

The app begins in the synthetic mode. Open **Workspace review** only for a
disposable paired demo workspace and state directory initialized through the
headless `pa` tool; they are not created by this archive. Approval does not
write a file. The separate Apply action revalidates the approved README.
Inspect uncertain outcomes instead of retrying them.

The opt-in named-session provider mode is separate from startup. It first
reviews the exact route, prompt and selected saved history. Confirming a send
does not save the completed answer; committing the turn is separate.

The package CI downloads its uploaded archive before verifying both binaries.
It exercises the extracted CLI with disposable private SQLite. On Linux it
also uses the extracted app and CLI for native controls against a disposable
trusted loopback TLS fixture. This does not validate customer deployment,
signing, updates, other CPU targets or a real provider account.

This is not an architecture compatibility matrix. See [the source project](
https://github.com/ViinaWang/agent-platform) for the CLI, current scope and
test evidence.
