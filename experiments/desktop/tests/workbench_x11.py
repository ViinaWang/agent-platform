#!/usr/bin/env python3
"""Native workbench controls on a synthetic root; no actual workspace files."""
import os
import subprocess

import linux_window as x11


def entry(app, wid, prefix, label, value):
    field = x11.expect(app, wid, prefix, (label,))
    x11.click(wid, field, label)
    x11.cmd("xdotool", "type", "--clearmodifiers", "--", value)


def run(scenario):
    with (x11.EVIDENCE / f"workbench-{scenario}-process.log").open("w") as log:
        app = subprocess.Popen(["./dist/pa-desktop", "--workbench"], stdout=log, stderr=subprocess.STDOUT)
        try:
            wid = x11.until_window(app, f"workbench-{scenario}")
            x11.cmd("xdotool", "windowfocus", "--sync", wid)
            prefix = f"workbench-{scenario}"
            entry(app, wid, prefix + "-setup", "Absolute workspace path", "/pa-workbench-demo")
            choose = x11.expect(app, wid, prefix + "-choose", ("Choose root",))
            x11.click(wid, choose, "Choose root")
            root = x11.expect(app, wid, prefix + "-root", ("Workspace root selected", "Browse root"))
            if scenario == "select":
                x11.click(wid, root, "Browse root")
                browse = x11.expect(app, wid, prefix + "-browse", ("Open folder docs", "Select first line README md"))
                x11.click(wid, browse, "Open folder docs")
                x11.expect(app, wid, prefix + "-folder", ("Select first line docs guide md",))
            query = "alpha" if scenario == "select" else "loading-fixture"
            entry(app, wid, prefix + "-query", "Search text", query)
            search = x11.expect(app, wid, prefix + "-search", ("Search root",))
            x11.click(wid, search, "Search root")
            if scenario == "cancel":
                loading = x11.expect(app, wid, prefix + "-loading", ("Loading from selected root", "Cancel request"))
                x11.click(wid, loading, "Cancel request")
                x11.expect(app, wid, prefix + "-terminal", ("Canceled No result selected",), ("Cancel request",))
                print("workbench cancel: observed in-flight cancel and no selection")
                return
            hit = "Select evidence docs guide md 3"
            results = x11.expect(
                app, wid, prefix + "-results",
                ("Results truncated", "Snippet truncated", hit),
                ("Evidence selected locally",),
            )
            x11.click(wid, results, hit)
            x11.expect(
                app, wid, prefix + "-selected",
                ("Evidence selected locally", "Selected evidence docs guide md lines 3 3", "Nothing attached or sent"),
            )
            print("workbench select: native choose root, browse, search, truncate, explicitly select line 3")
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
    x11.TITLE = "Personal Agent - Workbench"
    x11.EVIDENCE.mkdir(exist_ok=True)
    run("select")
    run("cancel")
