#!/usr/bin/env python3
"""Native production session flow on disposable SQLite and trusted loopback TLS."""

import http.server
import json
import os
from pathlib import Path
import ssl
import subprocess
import sys
import tempfile
import threading

import selected_file_x11 as native

TITLE = "Personal Agent - Local session provider"
MODEL = "local-desktop-fixture"
LIMIT = 64
FIRST = "Committed synthetic question. 仓颉。"
SECOND = "Another committed question."
MOCK = "[mock · local only] This is a fixed fixture reply. No model or tool was called."
PROMPT = "New exact local fixture input. 中文。"
ANSWER_PARTS = ("Trusted loopback reply. ", "完成。")
ANSWER = "".join(ANSWER_PARTS)


def openssl(folder, *args):
    subprocess.run(["openssl", *args], cwd=folder, check=True, stdout=subprocess.DEVNULL,
                   stderr=subprocess.DEVNULL, timeout=20)


def certs(folder):
    openssl(folder, "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2",
            "-subj", "/CN=PA desktop CI ephemeral CA", "-keyout", "ca.key", "-out", "ca.pem",
            "-addext", "basicConstraints=critical,CA:TRUE",
            "-addext", "keyUsage=critical,keyCertSign,cRLSign")
    openssl(folder, "req", "-new", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=127.0.0.1",
            "-keyout", "leaf.key", "-out", "leaf.csr")
    (folder / "leaf.ext").write_text("subjectAltName=IP:127.0.0.1\nextendedKeyUsage=serverAuth\n"
                                     "basicConstraints=critical,CA:FALSE\n", encoding="ascii")
    openssl(folder, "x509", "-req", "-in", "leaf.csr", "-CA", "ca.pem", "-CAkey", "ca.key",
            "-CAcreateserial", "-days", "2", "-extfile", "leaf.ext", "-out", "leaf.pem")


class Stream(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass  # Never log a request, token, or response body.

    def do_POST(self):
        expected = self.server.expected
        length = int(self.headers.get("Content-Length", "-1"))
        if (
            self.path != "/v1/chat/completions" or not (0 < length <= 64 * 1024)
            or self.headers.get("Authorization") is not None
            or self.headers.get("Accept") != "text/event-stream"
        ):
            self.server.rejected += 1
            self.send_error(400)
            return
        request = json.loads(self.rfile.read(length))
        if request != expected:
            self.server.rejected += 1
            self.send_error(400)
            return
        self.server.posts += 1
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        try:
            self.emit(ANSWER_PARTS[0])
            if self.server.wait_for_cancel:
                self.server.release.wait(20)
                return
            self.emit(ANSWER_PARTS[1])
            self.wfile.write(b'data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}\n\n'
                             b'data: [DONE]\n\n')
            self.wfile.flush()
        except (BrokenPipeError, ConnectionResetError, ssl.SSLError):
            pass

    def emit(self, text):
        data = {"choices": [{"index": 0, "delta": {"content": text}, "finish_reason": None}]}
        self.wfile.write(("data: " + json.dumps(data, ensure_ascii=False) + "\n\n").encode("utf-8"))
        self.wfile.flush()


def assert_absent(text):
    win = native.root()
    if win is None or any(native.match(node, text) for node in native.walk(win)):
        raise AssertionError(f"unexpected active native control: {text}")


def main(cli):
    with tempfile.TemporaryDirectory(prefix="pa-local-provider-x11-") as temp:
        folder = Path(temp)
        state = folder / "private session state"
        state.mkdir(mode=0o700)
        empty = folder / "empty-ca-directory"
        empty.mkdir()
        certs(folder)

        def sessions(action, *args, text=None):
            cmd = [cli, "sessions", "-action=" + action]
            if action != "operation-id":
                cmd.append("-state=" + str(state))
            result = subprocess.run(cmd + list(args), input=text, check=True,
                                    capture_output=True, encoding="utf-8", timeout=15)
            return json.loads(result.stdout)

        sessions("init")
        sid = sessions("create")["id"]
        session_arg = "-session-id=" + sid

        def append(rev, text):
            op = sessions("operation-id")["operation_id"]
            sessions("commit-mock", session_arg, "-expected-revision=" + str(rev),
                     "-operation-id=" + op, "-use-mock", "-message-stdin", text=text)

        def page():
            return sessions("read", session_arg)

        append(0, FIRST)
        append(1, SECOND)
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Stream)
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(folder / "leaf.pem", folder / "leaf.key")
        server.socket = tls.wrap_socket(server.socket, server_side=True)
        server.expected = {
            "model": MODEL, "stream": True, "n": 1, "max_completion_tokens": LIMIT,
            "messages": [{"role": "user", "content": FIRST}, {"role": "assistant", "content": MOCK},
                         {"role": "user", "content": PROMPT}],
        }
        server.rejected = 0
        server.posts = 0
        server.wait_for_cancel = False
        server.release = threading.Event()
        threading.Thread(target=server.serve_forever, daemon=True).start()
        endpoint = f"https://127.0.0.1:{server.server_port}/v1/chat/completions"
        env = dict(os.environ, SSL_CERT_FILE=str(folder / "ca.pem"), SSL_CERT_DIR=str(empty))

        def show(app, revision, expected_posts):
            native.until(app, f'Trusted endpoint: "{endpoint}"')
            native.until(app, f'Trusted model: "{MODEL}" ({LIMIT} output tokens max)')
            native.press(app, "Choose Local " + sid)
            native.until(app, f"Selected Local {sid} · saved revision {revision}")
            native.fill(app, "First saved revision", "1")
            native.fill(app, "Last saved revision", "1")
            native.fill(app, "New user prompt", PROMPT)
            native.press(app, "Preview exact send")
            native.until(app, "Exact send preview ready")
            native.until(app, f'Saved revision 1 · user: "{FIRST}"')
            native.until(app, f'Saved revision 1 · assistant: "{MOCK}"')
            native.until(app, f'New user prompt: "{PROMPT}"')
            if server.posts != expected_posts or server.rejected != 0 or page()["session"]["revision"] != revision:
                raise AssertionError("preview contacted the server or wrote a turn before consent")
            assert_absent("Commit completed turn")

        for scenario in ("commit", "stale", "stale-commit", "cancel"):
            with (native.EVIDENCE / f"local-provider-{scenario}.log").open("w") as log:
                app = subprocess.Popen(
                    ["./dist/pa-desktop", "--local-session-provider", "-state=" + str(state), session_arg,
                     "-endpoint=" + endpoint, "-model=" + MODEL, "-max-completion-tokens=" + str(LIMIT)],
                    env=env, stdout=log, stderr=subprocess.STDOUT,
                )
                try:
                    if scenario == "commit":
                        show(app, 2, 0)
                        native.press(app, "Confirm this send")
                        native.until(app, "Completed answer. Not saved.")
                        native.until(app, f'Completed assistant answer: "{ANSWER}"')
                        if server.posts != 1 or server.rejected != 0 or page()["session"]["revision"] != 2:
                            raise AssertionError("send was replayed, misrouted, or auto-committed")
                        native.press(app, "Commit completed turn")
                        native.until(app, "Saved in this local session at revision 3.")
                        rows = page()["turns"]
                        if len(rows) != 3 or rows[-1]["user_text"] != PROMPT or rows[-1]["assistant_text"] != ANSWER:
                            raise AssertionError("commit did not store the exact opted-in pair")
                        op = rows[-1]["operation_id"]
                        native.until(app, "Local operation ID: " + op)
                        loaded = sessions("lookup", session_arg, "-operation-id=" + op)
                        if loaded != rows[-1]:
                            raise AssertionError("operation ID did not resolve to the exact committed turn")
                        assert_absent("Commit completed turn")
                        print("live desktop: exact TLS preview, 0 POST before consent, one exact POST, no turn until explicit commit, operation lookup verified", flush=True)
                    elif scenario == "stale":
                        show(app, 3, 1)
                        append(3, "Fixture revision deliberately advanced.")
                        native.press(app, "Confirm this send")
                        native.until(app, "Stale session. No turn saved.")
                        if server.posts != 1 or server.rejected != 0 or page()["session"]["revision"] != 4:
                            raise AssertionError("stale preview contacted the endpoint or added a turn")
                        assert_absent("Confirm this send")
                        print("live desktop: changed revision refused stale send before any new POST", flush=True)
                    elif scenario == "stale-commit":
                        show(app, 4, 1)
                        native.press(app, "Confirm this send")
                        native.until(app, "Completed answer. Not saved.")
                        if server.posts != 2 or server.rejected != 0 or page()["session"]["revision"] != 4:
                            raise AssertionError("second completed response changed local state")
                        new_edit = "Fixture revision advanced after completed provider output."
                        append(4, new_edit)
                        native.press(app, "Commit completed turn")
                        native.until(app, "Stale session. No turn saved.")
                        p = page()
                        if server.posts != 2 or server.rejected != 0 or p["session"]["revision"] != 5 or p["turns"][-1]["user_text"] != new_edit:
                            raise AssertionError("stale commit replayed or overwrote the new local revision")
                        assert_absent("Commit completed turn")
                        print("live desktop: revision advanced after complete response; explicit Commit denied without another POST or turn", flush=True)
                    else:
                        server.wait_for_cancel = True
                        show(app, 5, 2)
                        native.press(app, "Confirm this send")
                        native.until(app, f'Unsaved stream: "{ANSWER_PARTS[0]}"')
                        native.press(app, "Cancel send")
                        native.until(app, "Cancelled. No turn saved.")
                        if server.posts != 3 or server.rejected != 0 or page()["session"]["revision"] != 5:
                            raise AssertionError("cancel retried the provider or added a turn")
                        assert_absent("Commit completed turn")
                        server.release.set()
                        print("live desktop: cancelled after an actual partial TLS stream; no commit or replay", flush=True)
                finally:
                    if app.poll() is None:
                        app.terminate()
                        try:
                            app.wait(timeout=3)
                        except subprocess.TimeoutExpired:
                            app.kill()
                    app.wait(timeout=3)
        server.release.set()
        server.shutdown()
        server.server_close()


if __name__ == "__main__":
    os.environ["GDK_BACKEND"] = "x11"
    os.environ.pop("NO_AT_BRIDGE", None)
    os.environ["GTK_MODULES"] = "atk-bridge"
    os.environ["GTK_THEME"] = "Adwaita:light"
    native.TITLE = TITLE
    native.EVIDENCE.mkdir(exist_ok=True)
    main(sys.argv[1])
