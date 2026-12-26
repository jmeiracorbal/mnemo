# Component boundaries

| Component | Owns | Does not own |
|---|---|---|
| `cmd/mnemo` | CLI, installation and service orchestration | Independent memory persistence |
| `internal/adapters/mcp` | MCP server, tool schemas, transport ownership and presentation | Agent-specific carriers, SQLite |
| `internal/adapters/native` | Native tool dispatch and workspace-scoped presentation | MCP transport, SQLite |
| `internal/adapters/agents`, shipped hooks | Agent-specific identity and carrier extraction | Common tool validation, session persistence |
| `internal/adapters/toolargs` | Shared typed tool arguments | Transport, agent-specific carrier extraction |
| `internal/projectmarker` | Authoritative workspace marker and project identity | Controller operations, persistence |
| `protocol` | Versioned domain DTOs, resource references, operation kinds and errors | Storage or transport implementation |
| `client` | Public invocation, active endpoint discovery, response validation | Local database access |
| `internal/events` | Message delivery, controller dispatch, recovery and configuration lifecycle | Agent-specific memory semantics |
| `internal/store` | Domain persistence, idempotency, transaction boundaries | MCP or particular harness dependencies |
| `internal/db` | sqlc queries, schema migration and recovery primitives | Agent or consumer policy |


```mermaid
flowchart LR
    Consumer["Consumer"] --> Client["client"]
    Client --> Protocol["protocol"]
    Client --> Events["internal/events"]
    Events --> Protocol
    Events --> Store["internal/store"]
    Store --> Protocol
    Store --> DB["internal/db"]
    DB --> SQLite[("SQLite")]
```


The arrows represent dependencies and invocation boundaries, not a requirement for every package to import only its immediate neighbor. Avoid domain-specific integration dependencies and parallel persistence paths. Use the same public operations from CLI, MCP, native agent tools and applications.

See [Architectural invariants](Architectural-Invariants).
