#!/usr/bin/env python3
"""Hosted native AT-SPI controls for the offline session send fixture."""

import os
import subprocess

import selected_file_x11 as native


def absent(label):
    window = native.root()
    if window is None or any(native.match(node, label) for node in native.walk(window)):
        raise AssertionError(f"unexpected native action: {label!r}")


def exercise(flag):
    suffix = flag.removeprefix("--session-send-")
    with (native.EVIDENCE / f"session-send-{suffix}.log").open("w") as log:
        app = subprocess.Popen(["./dist/pa-desktop", flag], stdout=log, stderr=subprocess.STDOUT)
        try:
            native.until(app, "Trusted endpoint: https://fixture.invalid/v1/chat/completions")
            native.until(app, "Trusted model: offline-fixture (256 output tokens max)")
            native.press(app, "Choose Research fixture")
            if flag == "--session-send-fixture":
                native.fill(app, "First saved revision", "1")
                native.fill(app, "Last saved revision", "2")
            else:
                native.press(app, "Send without saved history")
            native.fill(app, "New user prompt", "Please inspect the fixture. 中文。")
            native.press(app, "Preview exact send")
            native.until(app, 'New user prompt: "Please inspect the fixture. 中文。"')
            if flag == "--session-send-fixture":
                native.until(app, 'Saved revision 1 · user: "Research question. 你好。"')
                native.until(app, 'Saved revision 2 · assistant: "Second committed answer. 已保存。"')
            else:
                native.until(app, "No saved history selected.")
            absent("Commit completed turn")
            native.press(app, "Confirm this send")
            if flag == "--session-send-cancel-fixture":
                native.until(app, "Streaming fixture reply. Not saved.")
                native.press(app, "Cancel send")
                native.until(app, "Cancelled. No turn saved.")
                absent("Commit completed turn")
                print("session send: native cancellation unlocked no commit", flush=True)
                return
            native.until(app, "Completed answer. Not saved.")
            absent("Confirm this send")
            native.press(app, "Commit completed turn")
            if flag == "--session-send-stale-fixture":
                native.until(app, "Stale session. No turn saved.")
                absent("Commit completed turn")
                print("session send: native stale commit refused; no retry available", flush=True)
                return
            native.until(app, "Saved in this fixture session at revision 3.")
            absent("Commit completed turn")
            native.press(app, "Return to fixture sessions")
            native.press(app, "Choose Research fixture")
            native.until(app, "Selected Research fixture · saved revision 3")
            print("session send: native exact role/prompt/target preview, explicit consent, completed answer, separate commit and reopen", flush=True)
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
    native.TITLE = "Personal Agent - Session send fixture"
    native.EVIDENCE.mkdir(exist_ok=True)
    for mode in ("--session-send-fixture", "--session-send-cancel-fixture", "--session-send-stale-fixture"):
        exercise(mode)
