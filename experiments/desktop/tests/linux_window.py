#!/usr/bin/env python3
"""Only used on hosted Linux Xvfb; observe pixels and send real X11 input."""

import csv
import io
import os
from pathlib import Path
import re
import subprocess
import sys
import time

TITLE = "Personal Agent - Desktop fixture"
SCALE = 2
EVIDENCE = Path("evidence")


def cmd(*args, check=True):
    return subprocess.run(
        args, capture_output=True, text=True, check=check, timeout=7
    ).stdout


def words(text):
    return re.findall(r"[a-z0-9]+", text.lower())


class Frame:
    def __init__(self, window, stem):
        image = EVIDENCE / f"{stem}.png"
        cmd("import", "-window", window, "-resize", f"{SCALE * 100}%", str(image))
        tsv = cmd("tesseract", str(image), "stdout", "-l", "eng", "--psm", "11", "tsv")
        rows = csv.DictReader(io.StringIO(tsv), delimiter="\t")
        self.tokens = []
        self.boxes = []
        for row in rows:
            tokens = words(row["text"] or "")
            if not tokens:
                continue
            self.tokens.extend(tokens)
            self.boxes.extend([row] * len(tokens))
        (EVIDENCE / f"{stem}.ocr.txt").write_text(" ".join(self.tokens) + "\n")

    def find(self, label):
        target = words(label)
        for i in range(len(self.tokens) - len(target) + 1):
            if self.tokens[i : i + len(target)] == target:
                # Click the first word's center, not the antialiased edge.
                box = self.boxes[i]
                x = int(box["left"]) + int(box["width"]) // 2
                y = int(box["top"]) + int(box["height"]) // 2
                return x // SCALE, y // SCALE
        return None


def alive(app):
    if app.poll() is not None:
        raise RuntimeError(f"fixture exited with code {app.returncode}")


def until_window(app, scenario):
    end = time.monotonic() + 10
    while time.monotonic() < end:
        alive(app)
        info = cmd("xwininfo", "-name", TITLE, check=False)
        match = re.search(r"Window id:\s+(0x[0-9a-f]+)", info, re.I)
        if match and "Map State: IsViewable" in info:
            (EVIDENCE / f"{scenario}-window.txt").write_text(info)
            return match.group(1)
        time.sleep(0.1)
    raise RuntimeError("fixture window was not mapped")


def expect(app, window, stem, required, forbidden=()):
    end = time.monotonic() + 12
    while time.monotonic() < end:
        alive(app)
        frame = Frame(window, stem)
        if all(frame.find(x) for x in required) and not any(
            frame.find(x) for x in forbidden
        ):
            return frame
        time.sleep(0.12)
    raise AssertionError(
        f"{stem}: expected {required!r} and no {forbidden!r}; "
        f"saw {' '.join(frame.tokens)!r}"
    )


def click(window, frame, label):
    x, y = frame.find(label)
    cmd("xdotool", "mousemove", "--window", window, str(x), str(y), "click", "1")


def run(scenario, button, status):
    with (EVIDENCE / f"{scenario}-process.log").open("w") as log:
        app = subprocess.Popen(
            ["./dist/pa-desktop", "--review-fixture"], stdout=log, stderr=subprocess.STDOUT
        )
        try:
            window = until_window(app, scenario)
            click(
                window,
                expect(app, window, f"{scenario}-ready", ("Ready", "Start review")),
                "Start review",
            )
            gate = expect(
                app,
                window,
                f"{scenario}-gate",
                ("Approval needed", "Before", "After", "Approve once", "Decline", "Cancel"),
                ("Review complete",),
            )
            click(window, gate, button)
            required = (status, "Start review", "No files are changed")
            forbidden = ("Approval needed", "Approve once")
            if scenario == "allow":
                required += ("Preview limit last 512 characters", "Review complete")
                forbidden += ("Reading the demo fixture",)
            else:
                # Let a bounded settling interval elapse before accepting a terminal
                # state. A late queued tick must not produce a final delta.
                time.sleep(0.5)
                forbidden += ("Preview limit", "Review complete")
            expect(app, window, f"{scenario}-terminal", required, forbidden)
            print(f"{scenario}: mapped, clicked {button!r}, observed {status!r}", flush=True)
        finally:
            if app.poll() is None:
                app.terminate()
                try:
                    app.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    app.kill()
            app.wait(timeout=3)


def run_workspace(workspace, state):
    readme = Path(workspace) / "README.md"
    before = readme.read_bytes()
    with (EVIDENCE / "workspace-process.log").open("w") as log:
        app = subprocess.Popen(
            ["./dist/pa-desktop", "--review-fixture"], stdout=log, stderr=subprocess.STDOUT
        )
        try:
            window = until_window(app, "workspace")
            cmd("xdotool", "windowfocus", "--sync", window)
            ready = expect(app, window, "workspace-ready", ("Workspace review",))
            click(window, ready, "Workspace review")
            setup = expect(app, window, "workspace-setup", ("Workspace path", "State path", "Preview README"))
            click(window, setup, "Workspace path")
            cmd("xdotool", "type", "--clearmodifiers", "--", workspace)
            click(window, setup, "State path")
            cmd("xdotool", "type", "--clearmodifiers", "--", state)
            click(window, setup, "Preview README")
            gate = expect(app, window, "workspace-gate", ("Preview ready", "Before", "After", "Approve review", "Reject review"))
            click(window, gate, "Approve review")
            approved = expect(app, window, "workspace-approved", ("Approved README unchanged", "Apply to README"))
            if readme.read_bytes() != before:
                raise AssertionError("approve touched the README")
            click(window, approved, "Apply to README")
            expect(app, window, "workspace-applied", ("Applied to README",), ("Apply to README",))
            after = readme.read_bytes()
            if after == before or b"Original mock documentation" in after:
                raise AssertionError("separate Apply did not replace the fixture")
            print("workspace: real X11 preview, approve without write, separate apply", flush=True)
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
    os.environ["NO_AT_BRIDGE"] = "1"
    os.environ["GTK_THEME"] = "Adwaita:light"
    EVIDENCE.mkdir(exist_ok=True)
    run("allow", "Approve once", "Approved")
    run("deny", "Decline", "Declined")
    run("cancel", "Cancel", "Canceled")
    run_workspace(sys.argv[1], sys.argv[2])
