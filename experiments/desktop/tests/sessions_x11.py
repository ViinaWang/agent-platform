#!/usr/bin/env python3
"""Read-only session fixture exercise on the real native X11 window."""
import os
import subprocess

import linux_window as x11


def main():
    os.environ["GDK_BACKEND"] = "x11"
    os.environ["NO_AT_BRIDGE"] = "1"
    os.environ["GTK_THEME"] = "Adwaita:light"
    x11.TITLE = "Personal Agent - Sessions"
    x11.EVIDENCE.mkdir(exist_ok=True)
    with (x11.EVIDENCE / "sessions-process.log").open("w") as log:
        app = subprocess.Popen(
            ["./dist/pa-desktop", "--sessions"], stdout=log, stderr=subprocess.STDOUT
        )
        try:
            window = x11.until_window(app, "sessions")
            ready = x11.expect(app, window, "sessions-ready", ("Open Research log", "Open Build notes"))
            x11.click(window, ready, "Open Research log")
            research = x11.expect(
                app, window, "sessions-research",
                ("Saved research note", "Read result", "Start mock preview"),
                ("Approve once", "Apply to README"),
            )
            x11.click(window, research, "Start mock preview")
            live = x11.expect(app, window, "sessions-live", ("Streaming preview Not saved", "Interrupt preview"))
            x11.click(window, live, "Interrupt preview")
            interrupted = x11.expect(
                app, window, "sessions-interrupted",
                ("Interrupted preview Not saved", "Open Build notes"),
            )
            x11.click(window, interrupted, "Open Build notes")
            build = x11.expect(
                app, window, "sessions-build",
                ("Saved build summary", "Reopen saved turns"),
                ("Saved research note", "Interrupted preview"),
            )
            x11.click(window, build, "Reopen saved turns")
            x11.expect(app, window, "sessions-reopened", ("Saved build summary",), ("Interrupted preview",))
            print("sessions: native list, saved read result, interrupted preview, switch, reopen")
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
