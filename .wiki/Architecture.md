# Architecture overview

Mnemo is an autonomous memory system, not an extension of a particular harness. Its public contract separates domain operations from agent integrations and persistence technology. The normal data path is message-driven.


```mermaid
flowchart TB
    subgraph Consumers
        CLI["CLI"]
        MCP["MCP adapter"]
        Native["Native agent adapter"]
        App["External Go application"]
    end
    CLI --> Client
    MCP --> Client
    Native --> Client
    App --> Client
    Client["Public client + mnemo/1"] --> Transport
    Hooks["Lifecycle hooks"] --> Publisher["Event publisher"]
    Publisher --> Transport
    Transport["NATS request/reply + JetStream via go-events"]
    Transport --> Controller["Installation-wide controller"]
    Controller --> Store["Store: domain persistence and transactions"]
    Store --> SQL["Generated sqlc queries"]
    SQL --> DB[("SQLite + FTS5")]
    Transport --> Queue[("Durable JetStream streams")]
```


- **Queries:** request/reply messages to the controller; no mutation through query dispatch.
- **Commands:** durable messages for mutations; stable request identity and transactional outcome.
- **Events:** durable facts about agent execution, processed independently of the publisher's lifetime.

There is one normal owner of storage writes. Offline schema/recovery tools are explicitly guarded maintenance operations, not alternative routes for agent mutations. A missing controller is an error, not permission to open SQLite from an adapter.

The Store owns the explicit project-consolidation relation and its transactional updates. Execution namespaces and historical delivery identities remain immutable; current resource ownership is resolved by Mnemo's domain contract, never by transport routing or agent-specific logic. Adapters use the public ownership query for reference checks.

## Architecture guides

[Component boundaries](Component-Boundaries) explains ownership. [Public protocol](Public-Protocol) specifies the public interface; [Durable events](Durable-Events) describes delivery and [Storage and migrations](Storage-and-Migrations) explains transaction semantics. [Architectural invariants](Architectural-Invariants) defines contributor rules.

### Transaction capabilities

The Store uses one transaction lifecycle contract (`Transaction`), held only by its transaction manager, and distinct data-access contracts (`ReadTransaction` and `WriteTransaction`). WriteTransaction extends ReadTransaction but neither embeds the lifecycle contract. Queries dispatch to a read-domain implementation whose sqlc interface contains only the required read operations. Commands and events use the write transaction, which also exposes the read capability. A read inside an existing write transaction reuses its snapshot without obtaining mutation methods, raw database access, or commit/rollback control. The transaction owner alone manages completion; domain callbacks cannot commit or roll back the enclosing transaction or execute arbitrary transaction SQL. Durable command and delivery savepoints use fixed scopes managed by the transaction infrastructure. There is no read-only flag selecting an alternate implementation.

### Pure domain rules

The `internal/domain` package owns topic and tag suggestions, canonical topic and tag normalization, and learning extraction. MCP and native adapters call these rules directly; Store uses the same normalization and extraction when reading and persisting memory. The package depends only on the Go standard library. No database or controller is required for these pure computations. Store still owns transactional capture, privacy validation before storage, deduplication and persistence. No compatibility forwarding functions remain in Store or the MCP helpers.

Topic and tag suggestions must validate and redact private regions in every input field before classification or token extraction. The domain owns paired-marker redaction; the protocol maps privacy failures and prepares declared JSON content using that same rule. MCP save feedback uses public title/type and prepared JSON content without changing the original durable request. Ambiguous regions produce no suggestions.
