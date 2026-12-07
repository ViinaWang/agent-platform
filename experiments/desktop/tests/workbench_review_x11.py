#!/usr/bin/env python3
"""Hosted native AT-SPI linked-review tests on mock data and disposable files."""

import hashlib
import os
from pathlib import Path
import subprocess
import sys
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


SOURCE_LINE = "Needle=[.*] SELECTED_WORKBENCH_EVIDENCE 仓颉\r\n"
SOURCE = "OMITTED_BEFORE\r\n" + SOURCE_LINE + "OMITTED_AFTER\r\n"
MODIFIED = "OMITTED_CHANGED\r\n" + SOURCE_LINE + "OMITTED_AFTER\r\n"
BEFORE = "# Existing target\r\nOriginal bytes.\r\n"
DRAFT = "# Human draft\nExact replacement only. 中文。\n"


def no_excerpt_in_state(state):
    marker = b"SELECTED_WORKBENCH_EVIDENCE"
    digest = hashlib.sha256(SOURCE.encode("utf-8")).hexdigest().encode("ascii")
    for p in state.rglob("*"):
        if p.is_file():
            raw = p.read_bytes()
            if marker in raw or digest in raw:
                raise AssertionError("raw evidence appeared in private state")


def run_real(private, stale):
    scenario = "stale-nonexcerpt" if stale else "apply"
    root = Path(private) / ("workspace " + scenario)
    docs = root / "docs"
    docs.mkdir(parents=True)
    state = Path(private) / ("private state " + scenario)
    state.mkdir()
    source = docs / "source.txt"
    target = docs / "target.md"
    source.write_bytes(SOURCE.encode("utf-8"))
    target.write_bytes(BEFORE.encode("utf-8"))
    native.TITLE = "Personal Agent - Local workspace"
    with (native.EVIDENCE / f"local-linked-{scenario}.log").open("w") as log:
        app = subprocess.Popen(
            ["./dist/pa-desktop", "--local-workbench"], stdout=log, stderr=subprocess.STDOUT,
        )
        try:
            native.fill(app, "Absolute workspace path", str(root))
            native.press(app, "Choose root")
            native.until(app, "Workspace root selected")
            native.fill(app, "Search text", "Needle=[.*]")
            native.press(app, "Search root")
            native.press(app, "Select evidence: docs/source.txt:2")
            native.until(app, "Selected evidence: docs/source.txt, lines 2-2")
            if any(state.iterdir()):
                raise AssertionError("browse, search or capture created private state")
            native.press(app, "Review selected evidence")
            native.until(app, 'Selected excerpt: "Needle=[.*] SELECTED_WORKBENCH_EVIDENCE 仓颉\\r\\n"')
            native.press(app, "Attach selected evidence")
            native.until(app, "Evidence attached to this local review")
            if any(state.iterdir()):
                raise AssertionError("attachment created private state")
            native.fill(app, "Absolute review state", str(state))
            native.fill(app, "Relative review target", "docs/target.md")
            native.fill(app, "Exact human draft", DRAFT)
            native.press(app, "Initialize empty external review state")
            native.press(app, "Preview exact workbench change")
            native.until(app, "Exact workbench review ready")
            native.exact(target, BEFORE, "linked preview")
            if any(native.match(node, "Apply exact workbench draft") for node in native.walk(native.root())):
                raise AssertionError("preview exposed an apply control without approval")
            native.press(app, "Approve workbench draft")
            native.until(app, "Approved. Target unchanged.")
            native.exact(target, BEFORE, "linked approval")
            no_excerpt_in_state(state)
            if stale:
                source.write_bytes(MODIFIED.encode("utf-8"))
            native.press(app, "Apply exact workbench draft")
            if stale:
                native.until(app, "Evidence changed. Review denied.")
                native.exact(target, BEFORE, "stale non-excerpt denial")
                native.exact(source, MODIFIED, "edited non-excerpt preservation")
                print("local linked review: non-excerpt edit after approval denied Apply; target remained unchanged", flush=True)
            else:
                native.until(app, "Applied the separately approved draft.")
                native.exact(target, DRAFT, "separate linked Apply")
                native.exact(source, SOURCE, "distinct evidence source unchanged")
                print("local linked review: exact one-line capture and explicit link; preview/approval did not write; separate Apply wrote only the human draft", flush=True)
            if any(native.match(node, "Apply exact workbench draft") for node in native.walk(native.root())):
                raise AssertionError("terminal review still exposes Apply")
            no_excerpt_in_state(state)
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
        if sys.argv[1:] == ["--local"]:
            run_real(folder, False)
            run_real(folder, True)
            sys.exit(0)
        for flag in (
            "--workbench-review-fixture",
            "--workbench-review-stale-target-fixture",
            "--workbench-review-stale-evidence-fixture",
        ):
            run(flag, folder)
