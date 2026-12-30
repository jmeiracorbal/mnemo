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
This is a platform-specific contract, not an MCP-standard identity. The
empirical regression below checks the published runtime against this contract.
Older versions or callers without that metadata cannot perform
session-associated writes. Mnemo never substitutes a hook's last session.
The controller combines this verified identity, MCP transport ownership and
memory mutation in one durable `session.write` command.

## Empirical regression

The existing Linux CI job runs `TestOpenCodeCarrier` in `tests/opencode`
against the published v2.6.7 binary, pinned by SHA-256. The test and its
fixtures use only the Go standard library. A local deterministic inference
fixture requests a test-only MCP tool from two concurrent sessions in one
workspace. The stdio peer records actual initialize and tools/call messages,
including model-controlled spoofing arguments, and the test compares the
per-call metadata with the session IDs returned by OpenCode's API. A manual
compaction must complete before a further call is checked. The test uses
explicit legacy MCP negotiation and requires a shared initialized peer process.
No external model credentials are needed. The inference fixture returns a
structured checkpoint for the manual compaction request, and the test checks
that OpenCode recorded a completed compaction containing that summary before
the final tool call. CI logs contain the captured messages and the independent
native session IDs; a successful run is required for full verification.
