"""Exercise the published OpenCode runtime against a local deterministic provider."""
import argparse
import base64
import concurrent.futures
import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

VERSION = "2.6.7"
MARKERS = ("mnemo-carrier-a", "mnemo-carrier-b", "mnemo-carrier-after-compaction")
FORGED = "model-supplied-not-a-native-session"
PROBE = Path(__file__).resolve().parent / "fixtures" / "opencode" / "carrier_probe.py"


class Provider(BaseHTTPRequestHandler):
    """Emit tool calls based only on the synthetic prompt, never on a session ID."""
    def log_message(self, *_):
        pass

    def do_POST(self):
        if self.path != "/v1/chat/completions":
            self.send_error(404)
            return
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        messages = body["messages"]
        # Compaction/title requests get an ordinary text response. Only the
        # exact synthetic user prompt can request the test tool.
        users = [i for i, message in enumerate(messages) if message["role"] == "user"]
        marker = None
        if users:
            last = users[-1]
            content = messages[last].get("content")
            if isinstance(content, list):
                content = "".join(p.get("text", "") for p in content if p.get("type") == "text")
            if content in MARKERS and not any(m["role"] == "tool" for m in messages[last + 1:]):
                marker = content
        tools = [t["function"]["name"] for t in body.get("tools", []) if t.get("type") == "function"]
        call = marker is not None and "carrier_probe" in tools
        if call and marker in MARKERS[:2]:
            # Both sessions must be running at the same time, not two
            # independent CLI invocations that happen to use one directory.
            self.server.concurrent_prompts.wait(timeout=45)
        if call:
            arguments = {"marker": marker, "session_id": FORGED, "ai.opencode/sessionID": FORGED}
            delta = {"role": "assistant", "tool_calls": [{
                "index": 0, "id": "call_" + marker.replace("-", "_"), "type": "function",
                "function": {"name": "carrier_probe", "arguments": json.dumps(arguments)},
            }]}
            reason = "tool_calls"
        else:
            delta = {"role": "assistant", "content": "Synthetic probe response."}
            reason = "stop"
        common = {"id": "chatcmpl-probe", "object": "chat.completion.chunk",
                  "created": 1, "model": body["model"]}
        chunks = [
            {**common, "choices": [{"index": 0, "delta": delta, "finish_reason": None}]},
            {**common, "choices": [{"index": 0, "delta": {}, "finish_reason": reason}],
             "usage": {"prompt_tokens": 20, "completion_tokens": 10, "total_tokens": 30}},
        ]
        if body.get("stream") is not True:
            self.send_error(400, "expected streaming inference")
            return
        data = "".join("data: " + json.dumps(chunk) + "\n\n" for chunk in chunks) + "data: [DONE]\n\n"
        encoded = data.encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Content-Length", str(len(encoded)))
        self.end_headers()
        self.wfile.write(encoded)


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def available_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def verify(binary, root, provider):
    workspace = root / "workspace"
    workspace.mkdir()
    subprocess.run(["git", "init", "-q", str(workspace)], check=True)
    capture = root / "carrier.jsonl"
    log = root / "opencode.log"
    password = "local-synthetic-probe-password"
    port = available_port()
    config = {
        "model": "probe/probe",
        "providers": {"probe": {
            "package": "@opencode/ai/providers/openai-compatible",
            "settings": {"baseURL": f"http://127.0.0.1:{provider.server_port}/v1", "apiKey": "fixture"},
            "models": {"probe": {"name": "Probe", "capabilities": {"tools": True, "input": ["text"], "output": ["text"]},
                                 "limit": {"context": 100000, "output": 4096}}},
        }},
        "permissions": [{"action": "*", "resource": "*", "effect": "allow"}],
        "compaction": {"auto": False, "background": False},
        "mcp": {"servers": {"carrier": {
            "type": "local", "command": [sys.executable, str(PROBE), str(capture)],
            "protocol": "legacy", "codemode": False,
        }}},
    }
    # Isolate all config, caches and credentials from the runner. No real API key.
    env = {"PATH": os.environ["PATH"], "HOME": str(root / "home"),
           "XDG_CONFIG_HOME": str(root / "config"), "XDG_DATA_HOME": str(root / "data"),
           "XDG_CACHE_HOME": str(root / "cache"), "XDG_STATE_HOME": str(root / "state"),
           "OPENCODE_CONFIG_CONTENT": json.dumps(config),
           "OPENCODE_PASSWORD": password, "OPENCODE_DISABLE_MODELS_FETCH": "true",
           "OPENCODE_DISABLE_CLAUDE_CODE": "true", "OPENCODE_DISABLE_PROJECT_CONFIG": "true"}
    Path(env["HOME"]).mkdir()
    version_output = subprocess.check_output([binary, "--version"], env=env, text=True, timeout=30).strip()
    require(version_output == f"opencode v{VERSION}", f"unexpected OpenCode version: {version_output}")
    version = VERSION
    auth = base64.b64encode(f"opencode:{password}".encode()).decode()

    def api(path, payload=None, *, post=False, timeout=90):
        data = json.dumps(payload).encode() if payload is not None else None
        request = urllib.request.Request(
            f"http://127.0.0.1:{port}{path}", data=data,
            headers={"Authorization": "Basic " + auth, "Content-Type": "application/json"},
            method="POST" if post or payload is not None else "GET",
        )
        with urllib.request.urlopen(request, timeout=timeout) as response:
            raw = response.read()
            return json.loads(raw) if raw else None

    with log.open("w", encoding="utf-8") as output:
        server = subprocess.Popen([binary, "serve", "--hostname", "127.0.0.1", "--port", str(port)],
                                  cwd=workspace, env=env, stdout=output, stderr=output,
                                  start_new_session=True)
        try:
            deadline = time.monotonic() + 60
            while True:
                require(server.poll() is None, "OpenCode exited during startup")
                try:
                    api("/api/session", timeout=2)
                    break
                except (OSError, urllib.error.URLError):
                    require(time.monotonic() < deadline, "OpenCode did not become ready")
                    time.sleep(0.2)
            sessions = [
                api("/api/session", {"title": marker, "location": {"directory": str(workspace)},
                                     "model": {"providerID": "probe", "id": "probe"}})["data"]["id"]
                for marker in MARKERS[:2]
            ]
            require(sessions[0] != sessions[1], "OpenCode returned identical native sessions")

            def prompt(session, marker):
                api(f"/api/session/{session}/prompt", {"text": marker})
                api(f"/api/experimental/session/{session}/wait", post=True)

            with concurrent.futures.ThreadPoolExecutor(max_workers=2) as executor:
                futures = [executor.submit(prompt, session, marker)
                           for session, marker in zip(sessions, MARKERS[:2])]
                for future in futures:
                    future.result(timeout=100)

            api(f"/api/session/{sessions[0]}/compact", {})
            api(f"/api/experimental/session/{sessions[0]}/wait", post=True)
            history = api(f"/api/session/{sessions[0]}/message")["data"]
            require(any(m.get("type") == "compaction" and m.get("status") == "completed"
                        for m in history), "manual compaction was not confirmed")
            prompt(sessions[0], MARKERS[2])

            records = [json.loads(line) for line in capture.read_text().splitlines()]
            inits = [r for r in records if r["request"]["method"] == "initialize"]
            calls = [r for r in records if r["request"]["method"] == "tools/call"]
            require(inits, "no real MCP initialize request captured")
            expected = dict(zip(MARKERS, [*sessions, sessions[0]]))
            require(len(calls) == len(expected), f"unexpected number of MCP calls: {len(calls)}")
            seen = set()
            pids = set()
            for record in calls:
                params = record["request"]["params"]
                args = params["arguments"]
                marker = args["marker"]
                require(marker in expected and marker not in seen, "unexpected or repeated probe")
                require(args["session_id"] == FORGED and args["ai.opencode/sessionID"] == FORGED,
                        "model-controlled spoofing arguments did not reach the probe")
                require(params.get("_meta", {}).get("ai.opencode/sessionID") == expected[marker],
                        "OpenCode did not preserve the native identity of " + marker)
                seen.add(marker)
                pids.add(record["pid"])
            require(seen == set(expected), "missing probe call")
            require(len(pids) == 1 and pids <= {r["pid"] for r in inits},
                    "sessions did not share an initialized MCP process")
            # All data is generated in an isolated synthetic workspace. Preserve
            # the actual initialize/tools/call evidence in the CI log.
            print(json.dumps({"opencode_version": version, "sessions": sessions, "records": records,
                              "manual_compaction": "completed"}, indent=2))
        except BaseException:
            output.flush()
            print(log.read_text()[-12000:], file=sys.stderr)
            if capture.exists():
                print(capture.read_text(), file=sys.stderr)
            raise
        finally:
            os.killpg(server.pid, signal.SIGTERM) if server.poll() is None else None
            try:
                server.wait(timeout=15)
            except subprocess.TimeoutExpired:
                os.killpg(server.pid, signal.SIGKILL)
                server.wait(timeout=10)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("opencode", type=Path)
    args = parser.parse_args()
    provider = ThreadingHTTPServer(("127.0.0.1", 0), Provider)
    provider.concurrent_prompts = threading.Barrier(2)
    thread = threading.Thread(target=provider.serve_forever)
    thread.start()
    try:
        with tempfile.TemporaryDirectory(prefix="mnemo-opencode-carrier-") as directory:
            verify(str(args.opencode.resolve()), Path(directory), provider)
    finally:
        provider.shutdown()
        thread.join()
        provider.server_close()


if __name__ == "__main__":
    main()
