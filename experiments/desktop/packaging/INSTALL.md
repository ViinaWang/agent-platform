# PA Desktop development archive

This is a raw development archive from GitHub Actions, not an installer or a
supported release. The same app includes the offline simulation and an opt-in
local README review for an already initialized demo workspace. It does not
connect a model or read a workspace at startup.

1. Select the archive for your OS and CPU (`amd64` = x86-64, `arm64` = AArch64).
   Match its SHA-256 against the adjacent `.sha256` from the same Actions run.
   On macOS or Linux use `shasum -a 256 -c <checksum file>`; in PowerShell use
   `Get-FileHash <archive> -Algorithm SHA256` and compare the digest.
2. Extract to a new directory before launching. Keep `BUILD.json`,
   `DEPENDENCIES.txt` and `LICENSES/` for provenance and third-party notices.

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

This is not an architecture compatibility matrix. See [the source project](
https://github.com/ViinaWang/agent-platform) for the CLI, current scope and
test evidence.
