#!/usr/bin/env python3
"""Hosted Xvfb: real read-only workbench using native AT-SPI actions."""

import os
from pathlib import Path
import subprocess
import tempfile

import selected_file_x11 as native


if __name__ == "__main__":
    os.environ["GDK_BACKEND"] = "x11"
    os.environ.pop("NO_AT_BRIDGE", None)
    os.environ["GTK_MODULES"] = "atk-bridge"
    os.environ["GTK_THEME"] = "Adwaita:light"
    native.TITLE = "Personal Agent - Local workspace"
    native.EVIDENCE.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="pa-workbench-x11-") as folder:
        root = Path(folder) / "selected workspace"
        target = root / "docs" / "guide.md"
        target.parent.mkdir(parents=True)
        original = "Fixture header.\r\nNeedle=[.*] 仓颉\r\n"
        target.write_bytes(original.encode("utf-8"))
        with (native.EVIDENCE / "local-workbench-native.log").open("w") as log:
            app = subprocess.Popen(
                ["./dist/pa-desktop", "--local-workbench"],
                stdout=log, stderr=subprocess.STDOUT,
            )
            try:
                native.fill(app, "Absolute workspace path", str(root))
                native.press(app, "Choose root")
                native.until(app, "Workspace root selected")
                native.press(app, "Browse root")
                native.press(app, "Open folder: docs")
                native.until(app, "Select first line: docs/guide.md")
                native.fill(app, "Search text", "Needle=[.*]")
                native.press(app, "Search root")
                native.press(app, "Select evidence: docs/guide.md:2")
                native.until(app, "Evidence selected locally")
                native.until(app, "Selected evidence: docs/guide.md, lines 2-2")
                native.until(app, "Local selection only. Nothing attached or sent.")
                native.exact(target, original, "workspace browse, search and evidence selection")
                print("local-workbench: native AT-SPI browsed actual local fixture, found literal text, selected exact line, bytes unchanged", flush=True)
            finally:
                if app.poll() is None:
                    app.terminate()
                    try:
                        app.wait(timeout=3)
                    except subprocess.TimeoutExpired:
                        app.kill()
                app.wait(timeout=3)
