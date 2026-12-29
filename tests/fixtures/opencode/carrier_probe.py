"""Test-only legacy MCP peer: record the real inbound JSON-RPC requests."""
import json
import os
import sys
from pathlib import Path


def main():
    capture = Path(sys.argv[1])
    for line in sys.stdin:
        request = json.loads(line)
        method = request.get("method")
        if method in ("initialize", "tools/call"):
            record = {"pid": os.getpid(), "request": request}
            # One append per synthetic request, including the unmodified metadata.
            with capture.open("a", encoding="utf-8") as output:
                output.write(json.dumps(record) + "\n")
        if "id" not in request:
            continue
        if method == "initialize":
            result = {
                "protocolVersion": request["params"]["protocolVersion"],
                "capabilities": {"tools": {}},
                "serverInfo": {"name": "mnemo-carrier-probe", "version": "1"},
            }
        elif method == "tools/list":
            result = {"tools": [{
                "name": "probe",
                "description": "Record synthetic session carrier test",
                "inputSchema": {
                    "type": "object",
                    "properties": {
                        "marker": {"type": "string"},
                        "session_id": {"type": "string"},
                        "ai.opencode/sessionID": {"type": "string"},
                    },
                    "required": ["marker", "session_id", "ai.opencode/sessionID"],
                    "additionalProperties": False,
                },
            }]}
        elif method == "tools/call":
            if request["params"]["name"] != "probe":
                raise ValueError("unexpected tool name")
            result = {"content": [{"type": "text", "text": "carrier probe recorded"}]}
        elif method == "ping":
            result = {}
        else:
            print(json.dumps({
                "jsonrpc": "2.0", "id": request["id"],
                "error": {"code": -32601, "message": "Method not found"},
            }), flush=True)
            continue
        print(json.dumps({
            "jsonrpc": "2.0", "id": request["id"], "result": result,
        }), flush=True)


if __name__ == "__main__":
    main()
