# OpenCode MCP session carrier

The published OpenCode v2.6.7 implementation includes the native session
identity in every session-associated MCP tool call:

```json
{
  "params": {
    "_meta": {
      "ai.opencode/sessionID": "native-session-id"
    }
  }
}
```

Source: [OpenCode v2.6.7 MCP client](https://github.com/anomalyco/opencode/blob/v2.6.7/packages/core/src/mcp/client.ts).
This is a source-verified platform contract, not an MCP-standard identity; it
has not been captured against a running OpenCode.
Older versions or callers without that metadata cannot perform
session-associated writes. Mnemo never substitutes a hook's last session.
The controller combines this verified identity and MCP transport ownership
in one `session.resolve` command.

## Empirical regression

The existing Linux CI job runs `tests/opencode_carrier_test.py` against the
published v2.6.7 binary, pinned by SHA-256. A local deterministic inference
fixture requests a test-only MCP tool from two concurrent sessions in one
workspace. The stdio peer records actual initialize and tools/call messages,
including model-controlled spoofing arguments, and the test compares the
per-call metadata with the session IDs returned by OpenCode's API. A manual
compaction must complete before a further call is checked. The test uses
explicit legacy MCP negotiation and requires a shared initialized peer process.
No external model credentials are needed. CI logs contain synthetic captures;
this procedure is not a recorded successful capture until the test passes.
