#!/usr/bin/env python3
"""Drive the explicit legacy fixture from the cleanly extracted archive."""
import os
from pathlib import Path
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "tests"))
import linux_window as x11


def main():
    executable, empty, evidence = map(Path, sys.argv[1:])
    os.environ["GDK_BACKEND"] = "x11"
    os.environ["NO_AT_BRIDGE"] = "1"
    os.environ["GTK_THEME"] = "Adwaita:light"
    x11.EVIDENCE = evidence
    evidence.mkdir(exist_ok=True, parents=True)
    with (evidence / "package-process.log").open("w") as log:
        app = subprocess.Popen([str(executable), "--review-fixture"], cwd=empty, stdout=log, stderr=subprocess.STDOUT)
        try:
            window = x11.until_window(app, "package")
            start = x11.expect(app, window, "package-ready", ("Ready", "Start review", "Workspace review"))
            x11.click(window, start, "Start review")
            waiting = x11.expect(app, window, "package-gate", ("Approval needed", "Approve once"))
            x11.click(window, waiting, "Approve once")
            x11.expect(app, window, "package-approved", ("Approved", "No files are changed", "Review complete"))
            print("extracted Linux archive (--review-fixture): clicked mock approval, observed Approved")
        finally:
            if app.poll() is None:
                app.terminate()
                try:
                    app.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    app.kill()
            app.wait(timeout=3)


if __name__ == "__main__":
    main()
