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
