# Project invariants

Mnemo ships one Go binary. The binary owns every agent integration: `mnemo
setup refresh`, called by `install.sh` and `mnemo update`, installs global
instructions, MCP registration, hooks and skills. `mnemo doctor --fix` repairs
those integrations. Do not add a second registration path.

## Core invariants

- Project identity is only the `id` in `.mnemo`; never derive it from a path.
- Every memory-writing MCP caller explicitly passes canonical `project` and
  session-workspace `directory`. The controller resolves the execution and
  transport ownership atomically from a verified carrier. Callers never pass,
  infer or generate a Mnemo session identifier. One transport can own multiple
  executions; a configured agent without a verified carrier cannot write
  session-associated memory.
- Equivalent events preserve identical memory semantics across supported
  agents. A platform without a verified carrier declares that capability gap and
  does not register the affected tools; available tools keep identical
  semantics. Hooks may inject context, but must not create, close or write
  sessions.
- Schema changes require a new incremental migration and an updated
  `database/target_schema.sql`; never edit an existing migration.
- The binary version is the single consistency boundary. The MCP server
  reports the build-injected binary version, never a separate constant.
- A release becomes publicly visible only after candidate CI, complete local
  asset validation and remote draft verification. No build job publishes
  individual release assets. Installation examples do not pin concrete tags.

## Architecture and implementation boundaries

- Mnemo is an independent memory authority, not an implementation detail of an agent, harness or cloud service.
- Operations requiring the running controller use the public `mnemo/1` message contract: request/reply for queries, durable commands for mutations and durable events for execution facts.
- The controller owns normal storage access and execution lifecycle. CLI, MCP, native adapters and external clients must not open SQLite to bypass it. Guarded offline schema/recovery tools are maintenance, not another application path.
- Keep MCP and native input adapters under `internal/adapters/mcp` and
  `internal/adapters/native`. Share tool argument decoding only through
  `internal/adapters/toolargs`; agent-specific carrier extraction stays under
  `internal/adapters/agents`. CLI entry points orchestrate the adapters, and
  neither the controller nor persistence depends on tool argument decoding.
- Domain SQL belongs in `internal/db/queries/` and must use generated sqlc access. Do not construct SQL at runtime. Keep transaction-control statements within the Store's transaction boundary; they are not domain queries.
- Project consolidation separates immutable execution namespaces from current resource ownership. Persist a flat, explicit ownership relation in the same transaction as the resource move; never infer old destinations, revive retired projects, rewrite processed messages or discard pending deliveries. Reference ownership checks use the public controller contract.
- ReadTransaction and WriteTransaction share the read capability and use the same transaction infrastructure. Transaction is a separate lifecycle contract held only by the transaction manager; neither data-access contract exposes commit, rollback or arbitrary SQL execution. Read-domain dispatch uses restricted generated queries and a separate read implementation. Nested reads reuse the originating snapshot. Fixed durable savepoints are managed by the transaction infrastructure; transaction-control failures cannot be classified as definitive domain outcomes.
- Preserve durable identities, atomic outcomes and acknowledgement ordering. A client timeout is not a rollback of an accepted command.
- Event observations share the ordinary transactional creation and capture
  path, including privacy, content limits, project ownership and provenance.
  Distinct event identities must never be consolidated by content deduplication.
  Deduplication policies describe domain identity, not individual consumers;
  structured content preparation depends on its declared format, not origin.
- Prompt capture shares the observation content preparation policy. Failure
  to allocate a sync identifier must abort the write, never substitute a
  timestamp or another identity-generation mechanism.
- Archives preserve explicit project and sync identities. Missing identities
  are rejected atomically; content hashes cannot substitute for identity.
- Passive capture redacts the input before extraction and deduplicates
  prepared observation content only in the owning project. Transaction
  configuration is mandatory; missing hooks cannot select an alternate path.
- Treat missing primary identities as expected absence only at their lookup boundary. Missing referenced metadata, invalid persisted values and unexpected persistence failures must propagate as failures, not successful partial results. Limit SQL conflict suppression to the intended identity constraint and keep multi-record mutations atomic.
- Avoid temporal coupling between independent consumers. Distributed cancellation must not depend on which callback runs first or compensate with an expiring map of early cancellations.
- Do not introduce fallback execution paths, compatibility wrappers, parallel APIs, consumer-specific domain dependencies or unused components. Remove superseded code, tests and configuration.
- Organize tests by behavior and domain, share fixtures and test each distinct guarantee at its owning boundary. Retire obsolete mocks and duplicate assertions; do not add tests solely to reach a coverage percentage.

- Configuration defaults have a single source. Internal context formatting uses
  explicit options. Archive replay preserves existing prompt identity, session
  ownership and original provenance, including its absence.
- Passive capture consumes the final learning section only; it does not
  reuse earlier sections when the final section is empty or invalid.

See the [architecture overview](https://github.com/jmeiracorbal/mnemo/wiki/Architecture) and [testing strategy](https://github.com/jmeiracorbal/mnemo/wiki/Testing-Strategy).

## Required maintainer guides

| Before changing… | Read first |
|---|---|
| hooks, setup, or an agent integration | [`agent-integrations.md`](agent-integrations.md) |
| versions, installer/update behavior, or a release | [`releases.md`](releases.md) |
| database schema or sqlc queries | [`migrations.md`](migrations.md) |

## Verification

For code changes, run `go test ./...`, `go build ./...`, and `git diff --check`.
For a changed hook or setup flow, also follow the relevant guide's validation
checklist. Report the exact files, user impact, minimal fix, and verification
evidence; distinguish bugs, documentation issues, and design decisions.

- Session resolution is controller-owned. Agent memory writes use one durable `session.write` with explicit execution identity and exactly one typed mutation. The command ledger checks identity before resolving ownership; resolution, binding and the write share one savepoint. Rejected mutations roll back all domain effects. Independent `session.resolve` remains a lifecycle operation; no public operation binds a caller-selected stored session. Previously committed command results replay before validating the current operation catalog. New requests for retired operations are rejected durably.
- Preserve supplied provenance identifiers. Missing optional catalog fields are represented explicitly; malformed identifiers are rejected and missing client identity is not inferred from agent identity.
- Production persistence APIs and generated SQL must have actual production consumers. Tests inspect existing supported read paths; integration metadata has one authoritative source.
- Omitted optional provenance catalog metadata does not erase recorded fields. Only explicitly supplied values update that identity. Agent event mappings contain only fields consumed by the corresponding integration.

- Transport-only MCP sessions are unique among open, non-deleted sessions for the current project owner and instance ID. Verify concurrent durable commands against real SQLite, independent logical request IDs through the public protocol, and consolidation and closure semantics. Execution-bound sessions remain distinct on shared transports; reuse the existing durable transaction and resolution contract, not an additional lock, cache or binding path.
- Pure topic and tag suggestions, normalization and learning extraction belong to internal/domain. Store and input adapters share those rules without forwarding functions, SQL dependencies or duplicated algorithms.
- Canonical execution identity and its unchanged mnemo.execution.v1 key derivation belong to internal/domain. Agent registration and carrier extraction belong to adapters. Store, the controller and pure domain rules must not require agent registration for canonical identity. Do not retain aliases or agent-specific key derivation.
- Received event identity is validated and resolved by the canonical protocol.Event contract, with Store applying it before any durable effects. The transport boundary correlates delivery ID and subject and preserves the single existing wire encoding; do not derive identity in broker adapters or rewrite bytes for replay. A transport correlation failure is rejected before domain application. No native-agent registry or go-events type belongs to event semantics.
- TestComponentDependencies checks the actual Go production dependency graph, including transitive dependencies for domain, protocol, Store, client and event controller. Input adapters cannot depend on Store transitively or directly import database and broker implementations; shared tool arguments cannot depend on transport or storage. Existing doctor diagnostics are not an alternate memory mutation path. The test runs via go test ./... on the active build target; do not add another workflow or weaken the checks to accommodate an architectural violation.
- Check the actual SQL access package separately from the standard driver interface package: indirect value interfaces do not imply database access. Direct SQL and driver imports remain forbidden in restricted components, as do transitive SQL access dependencies outside the existing diagnostic path.

Topic and tag suggestions must validate and redact private regions in every input field before classification or token extraction. The domain owns paired-marker redaction; the protocol maps privacy failures and prepares declared JSON content using that same rule. MCP save feedback uses public title/type and prepared JSON content without changing the original durable request. Ambiguous regions produce no suggestions.
- Session cleanup uses the same durable session.close command for normal and orphan closure. Only the reaper determines process liveness; it reads open transport ownership through session.mcp_instances.list and submits the supplied stable request ID with the observed positive PID and opaque session tokens. The controller verifies the request identity and applies closure only to still-owned observed sessions, atomically with the command result. Concurrent additions are not closed by stale observations; the ordinary command ledger owns replay. No direct Store injection, process callbacks in persistence, or secondary closure path.
- TestComponentDependencies enforces the session reaper's contract-only imports and transitive dependencies. Store must not import process-state detection or the reaper. Session ownership token and request identity derivation are pure domain rules, independent of SQL row types. The transport-owned session close implementation is internal to Store's protocol dispatch, not another public mutation API.
