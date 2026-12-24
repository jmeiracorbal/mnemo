# Native agent integrations

MCP is not required when an agent exposes a suitable native extension API. Pi uses native tools and lifecycle events rather than a static MCP child process.


```mermaid
sequenceDiagram
    participant A as Pi extension
    participant M as Mnemo CLI adapter
    participant C as Controller
    participant S as Store
    A->>M: Tool request + native execution identity
    M->>C: Resolve / bind execution through public command
    C-->>M: Canonical session
    M->>C: Typed memory operation
    C->>S: Domain operation
    S-->>C: Result
    C-->>M: Response
    M-->>A: Tool result
```


The extension uses Pi's session manager to obtain its own native session ID. The controller derives the execution key. No native extension computes Mnemo session IDs, embeds SQL, or reads the database.

Shared argument decoders keep structured observation requests, exact writes, strict creation and filters consistent across MCP and native tools. Native project-specific reads and mutations use the workspace project validated by the CLI against .mnemo, even when the extension strips project and directory from the tool payload. Structured observation listing is restricted to that project; an explicit conflicting project filter or observation reference is rejected. Installation-wide administrative reads remain available through the public client and CLI, not through the native workspace tools. Native tools are registered synchronously during extension loading.

For lifecycle carrier rules and agent-specific implementation requirements, see [agent-integrations.md](https://github.com/jmeiracorbal/mnemo/blob/main/docs/maintainers/agent-integrations.md).
