#!/usr/bin/env python3
"""Hosted Linux Xvfb: explicit local session actions and reopen, via AT-SPI."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

import selected_file_x11 as native

native.TITLE = "Personal Agent - Local sessions"
PROMPT = "Local committed fixture 仓颉"
MOCK = "[mock · local only] This is a fixed fixture reply. No model or tool was called."


def run(label, interact):
    with (native.EVIDENCE / f"{label}.log").open("w") as log:
        app = subprocess.Popen(
            ["./dist/pa-desktop", "--local-sessions"], stdout=log, stderr=subprocess.STDOUT
        )
        try:
            interact(app)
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
    native.EVIDENCE.mkdir(exist_ok=True)
    cli = sys.argv[1]
    with tempfile.TemporaryDirectory(prefix="pa-sessions-native-") as state:
        state_flag = f"-state={state}"

        def cli_read(*args):
            return json.loads(subprocess.check_output(
                [cli, "sessions", state_flag, *args], text=True, timeout=10
            ))

        def select_one(app):
            items = cli_read("-action=list")["sessions"]
            if len(items) != 1:
                raise AssertionError("expected one committed local session")
            sid = items[0]["id"]
            native.press(app, "Open Local " + sid)
            return sid

        def create_and_commit(app):
            native.fill(app, "Private local session directory", state)
            native.press(app, "Initialize empty private directory")
            native.until(app, "Private local sessions opened.")
            native.press(app, "Create local session")
            native.until(app, "Created a local session.")
            sid = select_one(app)
            native.until(app, "Saved turns through revision 0")
            prior = cli_read("-action=read", "-session-id="+sid)
            if prior["turns"]:
                raise AssertionError("opening a session wrote a turn")
            native.fill(app, "Local message for mock turn", PROMPT)
            native.press(app, "Commit mock turn")
            native.until(app, "Mock turn committed locally.")
            native.until(app, "Saved turns through revision 1")

        def reopen(app):
            native.fill(app, "Private local session directory", state)
            native.press(app, "Open local sessions")
            native.until(app, "Private local sessions opened.")
            sid = select_one(app)
            native.until(app, "Saved turns through revision 1")
            p = cli_read("-action=read", "-session-id="+sid)
            if len(p["turns"]) != 1 or p["turns"][0]["user_text"] != PROMPT or p["turns"][0]["assistant_text"] != MOCK:
                raise AssertionError("reopened history differs from the one committed mock turn")

        run("native-local-commit", create_and_commit)
        run("native-local-reopen", reopen)
        msg = "local-session native AT-SPI: created; committed one explicit mock turn; reopened without duplicating it"
        (native.EVIDENCE / "native-local-sessions.txt").write_text(msg + "\n")
        print(msg, flush=True)
