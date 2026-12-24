# Component boundaries

| Component | Owns | Does not own |
|---|---|---|
| `cmd/mnemo` | CLI, installation and service orchestration | Independent memory persistence |
| `internal/mcp`, `internal/adapters`, shipped hooks | Agent translation, native identity and workspace validation | SQLite, internal session IDs, broker details in external consumers |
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
