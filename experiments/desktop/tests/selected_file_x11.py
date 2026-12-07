#!/usr/bin/env python3
"""Hosted Xvfb only: use native AT-SPI actions, never pixels or coordinates."""

import os
from pathlib import Path
import subprocess
import tempfile
import time

import pyatspi

TITLE = "Personal Agent - Selected file review"
EVIDENCE = Path("evidence")
BEFORE = "# Existing selected guide\n\nOriginal fixture text.\n"
AFTER = "# Existing selected guide\n\nA separately approved local update.\n"


def walk(node, depth=0):
    if depth > 12:
        return
    yield node
    for i in range(min(node.childCount, 64)):
        yield from walk(node.getChildAtIndex(i), depth + 1)


def root():
    desktop = pyatspi.Registry.getDesktop(0)
    for app in desktop:
        for window in app:
            if window.name == TITLE:
                return window
    return None


def match(node, label):
    if node.name == label:
        return True
    try:
        text = node.queryText()
        return text.characterCount == len(label) and text.getText(0, -1) == label
    except (NotImplementedError, AttributeError):
        return False


def until(app, label, interface=None):
    end = time.monotonic() + 15
    seen = []
    while time.monotonic() < end:
        if app.poll() is not None:
            raise RuntimeError(f"selected-file desktop fixture exited: {app.returncode}")
        try:
            window = root()
            if window:
                seen = []
                for node in walk(window):
                    if node.name:
                        seen.append(node.name)
                    if not match(node, label):
                        continue
                    if interface is None:
                        return node
                    try:
                        return getattr(node, interface)()
                    except (NotImplementedError, AttributeError):
                        continue
        except Exception:  # brief native object churn while a view is rebuilt
            pass
        time.sleep(0.12)
    (EVIDENCE / "selected-file-native-tree.txt").write_text("\n".join(seen) + "\n")
    raise AssertionError(f"selected-file control missing: {label!r}")


def fill(app, label, text):
    editable = until(app, label, "queryEditableText")
    if not editable.setTextContents(text):
        raise AssertionError(f"native text edit did not succeed: {label!r}")


def press(app, label):
    action = until(app, label, "queryAction")
    if action.nActions < 1 or not action.doAction(0):
        raise AssertionError(f"native control did not activate: {label!r}")


def exact(file, value, stage):
    if file.read_bytes() != value.encode("utf-8"):
        raise AssertionError(f"unexpected fixture bytes at {stage}")


if __name__ == "__main__":
    os.environ["GDK_BACKEND"] = "x11"
    os.environ.pop("NO_AT_BRIDGE", None)
    os.environ["GTK_MODULES"] = "atk-bridge"
    os.environ["GTK_THEME"] = "Adwaita:light"
    EVIDENCE.mkdir(exist_ok=True)

    with tempfile.TemporaryDirectory(prefix="pa-selected-x11-") as private:
        workspace = Path(private) / "workspace"
        state = Path(private) / "private state"
        target = workspace / "docs" / "guide.md"
        target.parent.mkdir(parents=True)
        state.mkdir()
        target.write_text(BEFORE, encoding="utf-8")
        with (EVIDENCE / "selected-file-native.log").open("w") as log:
            app = subprocess.Popen(
                ["./dist/pa-desktop", "--selected-file-review"],
                stdout=log, stderr=subprocess.STDOUT,
            )
            try:
                fill(app, "Absolute workspace", str(workspace))
                fill(app, "Absolute private state", str(state))
                fill(app, "Relative text file (slash form)", "docs/guide.md")
                press(app, "Initialize this empty external state folder")
                fill(app, "Exact replacement (local)", AFTER)
                press(app, "Preview selected file")
                until(app, "Selected file preview ready")
                exact(target, BEFORE, "preview")
                press(app, "Approve exact draft")
                until(app, "Approved. The file is unchanged.")
                exact(target, BEFORE, "approval")
                press(app, "Apply exact draft")
                until(app, "Applied the reviewed replacement.")
                exact(target, AFTER, "apply")
                message = "selected-file: native AT-SPI preview; approval left bytes unchanged; separate Apply wrote exact bytes"
                (EVIDENCE / "selected-file-native.txt").write_text(message + "\n")
                print(message, flush=True)
            finally:
                if app.poll() is None:
                    app.terminate()
                    try:
                        app.wait(timeout=3)
                    except subprocess.TimeoutExpired:
                        app.kill()
                app.wait(timeout=3)
