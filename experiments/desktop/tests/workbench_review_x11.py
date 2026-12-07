#!/usr/bin/env python3
"""Hosted native AT-SPI checks for the simulated linked-review UI only."""

import os
from pathlib import Path
import subprocess
import tempfile

import selected_file_x11 as native


def run(mode, private):
    with (native.EVIDENCE / f"{mode}-native.log").open("w") as log:
        app = subprocess.Popen(
            ["./dist/pa-desktop", mode], stdout=log, stderr=subprocess.STDOUT,
        )
        try:
            native.fill(app, "Absolute workspace path", "/pa-workbench-demo")
            native.press(app, "Choose root")
            native.until(app, "Workspace root selected")
            native.fill(app, "Search text", "alpha")
            native.press(app, "Search root")
            native.press(app, "Select evidence: docs/guide.md:3")
            native.press(app, "Review selected evidence")
            native.until(app, "Evidence: docs/guide.md, lines 3-3")
            native.press(app, "Attach selected evidence")
            native.until(app, "Evidence attached to this local review")
            native.fill(app, "Absolute review state", str(Path(private) / "not-opened"))
            native.fill(app, "Relative review target", "docs/review-target.md")
            native.fill(app, "Exact human draft", "# Host draft\n中文逐行。\n")
            native.press(app, "Preview exact workbench change")
            native.until(app, "Exact workbench review ready")
            native.press(app, "Approve workbench draft")
            if mode == "--workbench-review-stale-target-fixture":
                native.until(app, "Target or review binding changed. Review denied.")
                print("workbench review: native approval denied for stale target", flush=True)
                return
            native.until(app, "Approved. Target unchanged.")
            native.press(app, "Apply exact workbench draft")
            if mode == "--workbench-review-stale-evidence-fixture":
                native.until(app, "Evidence changed. Review denied.")
                print("workbench review: native apply denied for stale evidence", flush=True)
            else:
                native.until(app, "Simulated Apply completed. No files changed.")
                print("workbench review: native exact attachment, target/draft, preview, approval, and separate simulated Apply", flush=True)
        finally:
            if app.poll() is None:
                app.terminate()
                try:
                    app.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    app.kill()
            app.wait(timeout=3)


if __name__ == "__main__":
    os.environ["GDK_BACKEND"] = "x11"
    os.environ.pop("NO_AT_BRIDGE", None)
    os.environ["GTK_MODULES"] = "atk-bridge"
    os.environ["GTK_THEME"] = "Adwaita:light"
    native.TITLE = "Personal Agent - Workbench review fixture"
    native.EVIDENCE.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="pa-workbench-review-x11-") as folder:
        for flag in (
            "--workbench-review-fixture",
            "--workbench-review-stale-target-fixture",
            "--workbench-review-stale-evidence-fixture",
        ):
            run(flag, folder)
