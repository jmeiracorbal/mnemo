# Component boundaries

| Component | Owns | Does not own |
|---|---|---|
| `cmd/mnemo` | CLI, installation and service orchestration | Independent memory persistence |
| `internal/adapters/mcp` | MCP server, tool schemas, transport ownership and presentation | Agent-specific carriers, SQLite |
| `internal/adapters/native` | Native tool dispatch and workspace-scoped presentation | MCP transport, SQLite |
| `internal/adapters/agents`, shipped hooks | Agent-specific identity and carrier extraction | Common tool validation, session persistence |
| `internal/adapters/toolargs` | Shared typed tool arguments | Transport, agent-specific carrier extraction |
| `internal/projectmarker` | Authoritative workspace marker and project identity | Controller operations, persistence |
| `internal/domain` | Pure memory rules and canonical execution identity | Persistence, transport or adapter registration |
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
    Events -. "ControllerStore contract" .-> Store["internal/store"]
    Protocol --> Domain["internal/domain"]
    Store --> Domain
    Store --> Protocol
    Store --> DB["internal/db"]
    DB --> SQLite[("SQLite")]
```


Solid arrows show package dependencies; the dotted controller-to-Store arrow shows invocation through the existing ControllerStore contract, not an import of the concrete Store. The CLI composition root supplies the implementation. Avoid domain-specific integration dependencies and parallel persistence paths. Use the same public operations from CLI, MCP, native agent tools and applications.

See [Architectural invariants](Architectural-Invariants).

Canonical execution identity is derived in internal/domain, without consulting the adapter registry. Adapters retain platform-specific carrier extraction and validation; the domain derives the same key from explicit agent, project and native IDs. The controller and Store do not import concrete agent adapters or their registry. The execution namespace and existing key encoding are unchanged.

The root Go test `TestComponentDependencies` checks the production dependency graph using `go list -deps`. Domain is standard-library-only; protocol depends only on domain, UUID and the standard library. Store cannot depend on the client, transport or agent integrations; the client and event controller cannot depend on concrete persistence or agent integrations. Input adapters cannot import storage or broker implementations directly or depend on Store transitively. The existing diagnostic path through doctor remains separate from normal memory operations. Shared tool arguments do not depend on either input transport, agent registry or persistence. Checks run on the active Go build target, including Linux and macOS in CI, without a new runtime dependency or workflow.

The dependency check distinguishes database access through `database/sql` from transitive value interfaces in `database/sql/driver` (also used by UUID). Restricted components cannot import either directly. Domain, protocol, client, event controller and shared argument parsing cannot depend transitively on the SQL access package.

`internal/sessionreaper` consumes separate `SessionReader` and `SessionCloser` capabilities composed as `SessionLifecycle`. The controller composition root injects the public client after readiness; the detector reads inventory and reports guarded closures through the existing message contract, forwarding the opaque observed ownership tokens unchanged. Store only reads and mutates durable ownership, never calls process-liveness detection. Shutdown cancels and joins the detector before closing controller resources.

The dependency test enforces the reaper's contract-only dependency boundary. Neither the detector nor its transitive dependencies may access persistence, the broker, or concrete clients. The composition root injects the client and liveness function. The pure session ownership token and request identity derivation belong to `internal/domain`; Store translates rows and applies guarded mutations through its internal closure implementation.
