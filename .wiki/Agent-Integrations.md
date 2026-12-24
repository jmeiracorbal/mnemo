# Agent integrations

| Agent | Tool surface | Lifecycle surface |
|---|---|---|
| Claude Code | MCP | Session hooks |
| Codex | MCP | Session hooks |
| Cursor | MCP | Prompt hook |
| OpenCode | MCP | Agent extension events |
| Pi | Native tools | Native extension |

The installer configures global instructions, tool registration, hooks and skills through the Mnemo binary. Project activation is explicit. Agent-native identifiers remain native; the controller owns the corresponding Mnemo session.


```bash
mnemo setup status
mnemo setup refresh --agent=all
mnemo doctor --agent=all --path=.
```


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
