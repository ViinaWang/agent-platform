#!/usr/bin/env python3
"""Run the actual extracted root CLI in a clean directory, without a model."""

import json
from pathlib import Path
import subprocess
import sys
import tempfile


def smoke(binary, cwd):
    with tempfile.TemporaryDirectory(prefix="pa-cli-package-", dir=cwd) as temp:
        state = Path(temp) / "private session state"
        state.mkdir(mode=0o700)

        def call(action, *args, message=None):
            cmd = [str(binary), "sessions", "-action=" + action]
            if action != "operation-id":
                cmd.append("-state=" + str(state))
            result = subprocess.run(cmd + list(args), cwd=cwd, input=message,
                                    encoding="utf-8", capture_output=True,
                                    check=True, timeout=20)
            return json.loads(result.stdout)

        assert call("init")["initialized"]
        session = call("create")
        sid = "-session-id=" + session["id"]
        assert call("read", sid)["turns"] == []
        operation = call("operation-id")["operation_id"]
        user_text = "Extracted PA CLI fixture. 仓颉。"
        row = call("commit-mock", sid, "-expected-revision=0", "-operation-id=" + operation,
                   "-use-mock", "-message-stdin", message=user_text)
        saved = call("read", sid)
        assert saved["session"]["revision"] == 1 and saved["turns"] == [row]
        assert row["user_text"] == user_text
        assert row["assistant_text"].startswith("[mock · local only]")
        assert call("lookup", sid, "-operation-id=" + operation) == row
        print("downloaded CLI: private SQLite create, explicit mock commit, reopen, exact operation lookup")


if __name__ == "__main__":
    smoke(Path(sys.argv[1]).resolve(strict=True), Path(sys.argv[2]).resolve(strict=True))
