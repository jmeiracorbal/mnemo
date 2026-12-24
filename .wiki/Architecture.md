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

## Architecture guides

[Component boundaries](Component-Boundaries) explains ownership. [Public protocol](Public-Protocol) specifies the public interface; [Durable events](Durable-Events) describes delivery and [Storage and migrations](Storage-and-Migrations) explains transaction semantics. [Architectural invariants](Architectural-Invariants) defines contributor rules.
