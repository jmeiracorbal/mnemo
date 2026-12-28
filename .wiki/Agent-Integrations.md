# Agent integrations

| Agent | Tool surface | Lifecycle surface |
|---|---|---|
| Claude Code | MCP | Session hooks |
| Codex | MCP | Session hooks |
| Cursor | MCP; signed per-call credential from a `preToolUse` hook | Prompt context; session writes verified by `internal/requestauth` |
| OpenCode | MCP (verified native metadata in v2.6.7) | Agent extension events |
| Pi | Native tools | Native extension |

The installer configures global instructions, tool registration, hooks and skills through the Mnemo binary. Project activation is explicit. Agent-native identifiers remain native; the controller owns the corresponding Mnemo session. A configured agent must supply an unambiguous per-call or inherited identity for session-associated writes. The Cursor candidate carrier in this branch requires local transport and provenance validation before merge. No temporary file or hook ordering substitutes for identity.


```bash
mnemo setup status
mnemo setup refresh --agent=all
mnemo doctor --agent=all --path=.
```


A project without a marker is intentionally inactive. An invalid marker, unavailable controller or failed event publication is reported through the integration's hook diagnostics or notifications, rather than represented as empty memory or a successful connection. Run `mnemo doctor` to investigate. No alternate memory store is used.

Codex may require an interactive hook trust review. Claude Code respects `CLAUDE_CONFIG_DIR`; otherwise it uses the standard home configuration. Do not install a second Mnemo agent plugin or MCP registration.


```mermaid
flowchart LR
    A["Native execution ID"] --> B["Agent adapter"]
    P["Canonical project + workspace"] --> B
    B --> C["Controller"]
    C --> D["Canonical execution key"]
    D --> E["Mnemo session"]
```


See [MCP integration](MCP-Integration), [Native agent integrations](Native-Agent-Integrations), and the [integration maintainer guide](https://github.com/jmeiracorbal/mnemo/blob/main/docs/maintainers/agent-integrations.md).

The project-scoped Cursor rules have one canonical source at `templates/rules/cursor.mdc`; global instructions remain a distinct template. Pi consumes the Go event mapping registry. OpenCode registers its hooks directly in the shipped plugin, which owns its event translation; it has no duplicate unused registry entry.
