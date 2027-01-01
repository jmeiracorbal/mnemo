# Storage and migrations

The local data directory defaults to `~/.mnemo`. SQLite stores memory in `memory.db`; FTS5 supports full-text search. JetStream stores durable delivery state alongside the installation's data. Do not move or edit a live database as a substitute for the controller.

## Logical model


```mermaid
erDiagram
    PROJECT ||--o{ SESSION : owns
    SESSION ||--o{ OBSERVATION : contains
    SESSION ||--o{ PROMPT : contains
    SESSION ||--o{ SESSION_TAG : has
    OBSERVATION ||--o{ OBSERVATION_TAG : has
    OBSERVATION ||--o{ EXTENSION_VALUE : attaches
    EXTENSION_SCHEMA ||--o{ EXTENSION_VALUE : defines
```


The diagram describes domain relationships, not the physical SQL schema. Project ownership for memories is derived from their session. Provenance, extension metadata, revisions and processed-message records are also stored in SQLite.

## Transaction model


```mermaid
flowchart TD
    A["Begin transaction"] --> B["Reserve stable request identity"]
    B --> C{"Already recorded?"}
    C -->|Yes| D["Return prior result or conflict"]
    C -->|No| E["Savepoint and domain mutation"]
    E --> F{"Domain failure?"}
    F -->|Yes| G["Roll back domain changes to savepoint"]
    F -->|No| H["Keep domain changes"]
    G --> I["Persist typed outcome"]
    H --> I
    I --> J["Commit transaction"]
    D --> J
    J --> K["Reply and acknowledge delivery"]
```


Unexpected transaction errors abort the transaction and leave delivery unacknowledged for recovery. Typed domain failures retain their outcome without partial domain changes. Event application similarly records its processed identity in the transaction.

## SQL and schema

Domain queries belong in `internal/db/queries/*.sql`; sqlc generates typed access in `internal/db/generated`. Do not concatenate runtime SQL or duplicate queries in domain code. Transaction control is part of the Store's transaction boundary; the current implementation uses fixed savepoint statements there.

Fresh installations apply numbered migrations. `database/target_schema.sql` describes the final schema for validation, not an alternative initialization path. Existing migrations are immutable; dirty, unknown or checksum-mismatched migration histories are rejected. See the [maintainer migration guide](https://github.com/jmeiracorbal/mnemo/blob/main/docs/maintainers/migrations.md).

## Export and import


```bash
mnemo export memories.json
mnemo import memories.json
```


Archives are explicit data transfers through Mnemo, not live database copies. A schema must be registered before importing observations that refer to it. For consistent SQLite recovery points during upgrades, see [Recovery and lifecycle](Recovery-and-Lifecycle).

## Project consolidation (migration 0041)

`project_consolidations` stores the explicitly authorized source namespace and current owner. The source project row is retained as a tombstone; foreign keys and historical execution/message identities remain intact. A consolidation updates session ownership, flattens existing relations and retires the source in one transaction. No existing migration is changed. Historical tombstones created before this relation existed cannot prove a destination and are not automatically mapped.

The database recovery snapshot preserves consolidation relations and durable execution state. Portable memory archives remain resource exports, not full controller backups: they export current ownership and do not recreate historical execution/consolidation state in another installation.

Read and write capabilities share the SQLite transaction infrastructure and generated SQL, but neither includes the lifecycle contract. Read views are restricted to query capabilities, including when nested in a command. The manager alone completes or rolls back the transaction. Fixed command and delivery savepoints are managed within that infrastructure; a savepoint-control failure aborts the enclosing transaction rather than recording a definitive domain outcome. No separate connection or persistence path is introduced for nested reads.

Provenance catalog identifiers preserve the supplied identities, including case and model delimiters. Invalid identifiers are rejected rather than rewritten. The catalog's explicit `unknown` and `none` values describe missing metadata and non-applicable MCP identity respectively; they are not substitutes for malformed input. MCP client identity and name are never inferred from the agent. A completely absent provenance context remains absent. Historical catalog rows are preserved.

Catalog metadata updates are partial: an omitted model provider, MCP client name, version or transport leaves that catalog field unchanged. Explicit non-empty values update the existing identity. These fields describe shared current catalog metadata, not immutable per-observation snapshots. No metadata is copied from a different catalog identity.

## Project pruning (migration 0042)

`pruned_projects` records every explicitly retired namespace, including the owner and all of its consolidated identities, separately from consolidation tombstones and other inactive identities. The existing project rows, consolidation relations, retired execution identities and durable processing ledgers are retained. The controller resolves the ownership group once per plan, reads ordered typed rows through sqlc and revalidates the same snapshot inside the existing command transaction. Resource reads and mutations target the canonical owner once, while execution bindings and retirement markers use the explicit namespace set. A consolidated namespace that still owns session rows or remains active blocks pruning; the retirement relation is the single exclusion criterion for delayed events, statistics and portable exports. Its retirement and typed result commit atomically. Logical memory removal is not physical erasure; portable exports exclude pruned groups, and previously created archives and backups are unchanged.
