#!/usr/bin/env python3
"""Exercise the real no-argument offline Home with disposable local state."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

import selected_file_x11 as native

MOCK_TEXT = "A committed native Home mock turn. 仓颉。"
DRAFT_TEXT = "An unsent local draft. 只在这个窗口。"
SOURCE = "Omitted header.\r\nExact Home evidence. 中文。\r\nOmitted footer.\r\n"
BEFORE = "# Current target\r\nOriginal bytes.\r\n"
AFTER = "# Approved target\nA separately submitted human draft.\n"


def require_absent(*labels):
    win = native.root()
    if win is None:
        raise AssertionError("no live Home accessibility tree")
    for label in labels:
        if any(native.match(node, label) for node in native.walk(win)):
            raise AssertionError(f"unexpected Home action: {label!r}")


def assert_session(cli, state, sid, revision):
    page = json.loads(subprocess.check_output(
        [cli, "sessions", "-action=read", "-state=" + str(state), "-session-id=" + sid],
        encoding="utf-8", timeout=15,
    ))
    if page["session"]["revision"] != revision or len(page["turns"]) != revision:
        raise AssertionError("wrong local session revision")
    if revision and page["turns"][0]["user_text"] != MOCK_TEXT:
        raise AssertionError("committed pair changed or dirty draft was written")


def exercises(app, cli, folder):
    session_state = folder / "private session state"
    session_state.mkdir(mode=0o700)
    review_state = folder / "private review state"
    review_state.mkdir(mode=0o700)
    workspace = folder / "disposable workspace"
    docs = workspace / "docs"
    docs.mkdir(parents=True)
    source, target = docs / "source.txt", docs / "target.md"
    source.write_bytes(SOURCE.encode("utf-8"))
    target.write_bytes(BEFORE.encode("utf-8"))

    native.until(app, "Offline Home")
    require_absent("Provider review", "Confirm this send", "Approve workbench draft", "Apply exact workbench draft")
    if any(session_state.iterdir()) or any(review_state.iterdir()):
        raise AssertionError("opening offline Home initialized state")
    native.press(app, "Sessions")
    native.until(app, "Home / Sessions")
    require_absent("Provider review")
    native.fill(app, "Private local session directory", str(session_state))
    native.press(app, "Initialize empty private directory")
    native.until(app, "Private local sessions opened.")
    native.press(app, "Create local session")
    native.until(app, "Created a local session.")
    items = json.loads(subprocess.check_output(
        [cli, "sessions", "-action=list", "-state=" + str(session_state)], encoding="utf-8", timeout=15
    ))["sessions"]
    if len(items) != 1:
        raise AssertionError("Home did not create exactly one session")
    sid = items[0]["id"]
    native.press(app, "Open Local " + sid)
    native.until(app, "Saved turns through revision 0")
    native.until(app, "Provider review")
    assert_session(cli, session_state, sid, 0)
    native.fill(app, "Local message for mock turn", MOCK_TEXT)
    native.press(app, "Commit mock turn")
    native.until(app, "Mock turn committed locally.")
    native.until(app, "Saved turns through revision 1")
    assert_session(cli, session_state, sid, 1)

    native.fill(app, "Local message for mock turn", DRAFT_TEXT)
    native.press(app, "Home")
    native.until(app, "Discard the unsaved draft?")
    native.press(app, "Keep editing")
    prompt = native.until(app, "Local message for mock turn", "queryText")
    if prompt.getText(0, -1) != DRAFT_TEXT:
        raise AssertionError("Keep editing changed draft text")
    native.press(app, "Home")
    native.press(app, "Discard draft and continue")
    native.until(app, "Offline Home")
    assert_session(cli, session_state, sid, 1)
    native.press(app, "Sessions")
    native.fill(app, "Private local session directory", str(session_state))
    native.press(app, "Open local sessions")
    native.until(app, "Private local sessions opened.")
    native.press(app, "Open Local " + sid)
    native.until(app, "Saved turns through revision 1")
    assert_session(cli, session_state, sid, 1)
    if native.until(app, "Local message for mock turn", "queryText").getText(0, -1):
        raise AssertionError("discarded draft was restored on explicit reopen")
    native.press(app, "Home")
    native.until(app, "Offline Home")

    native.press(app, "Reviews")
    native.until(app, "Review status only")
    require_absent("Attach selected evidence", "Approve exact draft", "Apply exact draft",
                   "Approve workbench draft", "Apply exact workbench draft")
    native.press(app, "Home")
    native.until(app, "Offline Home")

    native.press(app, "Workspace")
    native.until(app, "Home / Workspace")
    native.fill(app, "Absolute workspace path", str(workspace))
    native.press(app, "Choose root")
    native.until(app, "Workspace root selected")
    native.fill(app, "Search text", "Exact Home evidence")
    native.press(app, "Search root")
    native.press(app, "Select evidence: docs/source.txt:2")
    native.until(app, "Selected evidence: docs/source.txt, lines 2-2")
    native.press(app, "Review selected evidence")
    native.until(app, "Home / Reviews")
    native.press(app, "Attach selected evidence")
    native.until(app, "Evidence attached to this local review")
    native.fill(app, "Absolute review state", str(review_state))
    native.fill(app, "Relative review target", "docs/target.md")
    native.fill(app, "Exact human draft", AFTER)
    native.press(app, "Initialize empty external review state")
    native.press(app, "Preview exact workbench change")
    native.until(app, "Exact workbench review ready")
    native.exact(target, BEFORE, "Home preview")
    require_absent("Apply exact workbench draft")
    native.press(app, "Approve workbench draft")
    native.until(app, "Approved. Target unchanged.")
    native.exact(target, BEFORE, "Home approval")
    native.press(app, "Apply exact workbench draft")
    native.until(app, "Applied the separately approved draft.")
    native.exact(target, AFTER, "Home separate Apply")
    native.exact(source, SOURCE, "distinct Home evidence file")
    require_absent("Apply exact workbench draft")
    print("no-flags Home: offline until explicit navigation; private session setup/create/mock commit; discard gated; ordinary Reviews read-only; linked approval did not write before separate Apply", flush=True)


if __name__ == "__main__":
    os.environ["GDK_BACKEND"] = "x11"
    os.environ.pop("NO_AT_BRIDGE", None)
    os.environ["GTK_MODULES"] = "atk-bridge"
    os.environ["GTK_THEME"] = "Adwaita:light"
    native.TITLE = "Personal Agent - Home"
    native.EVIDENCE.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="pa-home-native-") as temp, (native.EVIDENCE / "home-native.log").open("w") as log:
        app = subprocess.Popen(["./dist/pa-desktop"], stdout=log, stderr=subprocess.STDOUT)
        try:
            exercises(app, sys.argv[1], Path(temp))
        finally:
            if app.poll() is None:
                app.terminate()
                try:
                    app.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    app.kill()
                app.wait(timeout=3)
