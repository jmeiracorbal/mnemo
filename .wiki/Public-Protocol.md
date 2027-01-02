# Public protocol

`mnemo/1` is the public, versioned domain contract. It is independent of the executable version, the resource URI scheme and the internal NATS subjects. Go consumers use `github.com/jmeiracorbal/mnemo/v2/client` and `github.com/jmeiracorbal/mnemo/v2/protocol`.

## Resource identity

`mnemo://<project-id>/observations/<sync-id>`

Project identity belongs to Mnemo; the observation identity is persistent. SQLite row IDs are internal. An observation update cannot change project ownership. Use project-level operations for deliberate project consolidation.

## Operation model

The operation catalog classifies each operation as query, command or event. The catalog is the source of truth; do not introduce a second string-based RPC interface.

| Domain | Examples |
|---|---|
| Observations | observation.create, observation.get, observation.search, observation.list, observation.update, observation.delete |
| Context | context.build |
| Sessions and prompts | session.resolve, session.write, session.close, session.mcp_instances.list, prompt.create |
| Execution and delivery diagnostics | execution.bindings.check, execution.bindings.repair, delivery.failures.check |
| Tags | tag.list, tag.stats, tag.related, tag.merge |
| Curation | memory.review, memory.consolidation.plan, memory.consolidate |
| Projects | project.list, project.ownership.check, project.merge.plan, project.merge, project.rename.plan, project.rename, project.prune.plan, project.prune, project.identity.migrate |
| Schema and limits | extension.schema.list, limits.get |
| Archive and events | archive.export, archive.import, event.publish |

The [catalog](https://github.com/jmeiracorbal/mnemo/blob/main/protocol/operations.go) is exhaustive; the table is illustrative.

## Session resolution

`session.write` accepts an explicit session resolution context (native
identity, transport ownership, or both) and exactly one existing typed
observation, prompt or passive capture mutation. The selected write must
match the execution's project and cannot specify a stored session ID.
Configured adapters verify their native carrier before submission. The
controller reserves the request identity, resolves the session and its
ownership, and commits the write and durable result together. Rejected
mutations leave no partial session, binding or memory effects; identical
requests return the stored outcome, and a changed payload with the same
request ID is rejected before resolving a session.

`session.resolve` retains its independent lifecycle contract. Standalone
observation creation and writes to explicitly resolved sessions retain their
existing public contracts. Agent adapters do not use those operations as
an alternative to `session.write`. Independent native executions sharing
a connection remain separate; missing native identity never triggers
transport-only resolution for a configured agent.

## Requests and errors

Requests carry a protocol version, operation, request ID where required, and typed payload. A response carries its version, correlation identity and either payload or a typed error. Strict creation, stale revisions and incompatible request-ID reuse produce machine-readable conflict reasons. Exact content writes reject incompatible input rather than silently transform it. Query expiration and cancellation use the explicit `deadline_exceeded` and `canceled` error codes; Go callers can match `context.DeadlineExceeded` and `context.Canceled` with `errors.Is`. A deadline is not an internal error. These query semantics do not turn an accepted durable command into a canceled mutation.

Archive imports require the original project and stable sync identities for observations and prompts. Missing identities are rejected atomically; importing by content hash or synthesizing a replacement identity is not supported. Reimporting an existing prompt with the same project and session leaves it unchanged; conflicting project or session ownership is rejected. Missing original provenance remains absent.

For all durable mutations, preserve the original request ID and payload across retries. The request outcome is recorded inside the same transaction. Read-only calls do not use the durable mutation ledger.

See [Go client](Go-Client), [Observation extensions](Observation-Extensions) and [Durable events](Durable-Events).

### Consolidated project namespaces

`project.ownership.check` is a read-only query accepting `project_id` and `reference_project_id`. It succeeds when both explicit namespaces have the same current owner, and otherwise returns a typed project mismatch. It does not authenticate a remote caller or grant access by itself.

An authorized `project.merge` or `project.identity.migrate` persists the source-to-owner relation atomically with resource movement. Original resource references remain resolvable; scoped search and list results use the requested namespace, while unscoped queries and archive exports identify the current owner. A replay returns its originally committed outcome without modification. Existing command/event payloads retain their original encoding and identity.

### Retired session binding operation

`session.resolve` is the independent public session resolution operation; `session.write` resolves ownership inside an atomic memory mutation. The unused `session.bind_execution` operation has been removed from the catalog and Go client. Callers must provide native and/or MCP transport identity, not choose a stored session for rebinding. Previously committed request results replay unchanged with the same request ID and payload bytes. An unprocessed request for a retired operation receives a recorded permanent rejection; no obsolete execution path is retained.

### Open MCP instances

`session.mcp_instances.list` is a read-only installation-wide query without input payload. It returns `{"instances":[{"instance_id":"...","pid":123,"close_request_id":"...","observed_tokens":["..."]}]}`: distinct recorded instance/PID pairs associated with open, non-deleted transport-owned sessions and a recorded PID. A transport may own sessions in several projects. Native-only and closed sessions are excluded. The query reports recorded ownership, not process liveness. Each close_request_id is an opaque stable identity of the observed open session set for that instance and PID. Repeated reads and controller restarts preserve it while the set is unchanged. Orphan detection ignores non-positive PIDs. An exited process is reported with the supplied close_request_id and session.close input containing instance_id, expected_pid and observed_tokens. Tokens bind individual observed sessions to the recorded owner without exposing session IDs. The transaction verifies the request identity and closes only observed sessions still matching that instance and PID. Sessions added after observation or already closed are unaffected; later observations can close any remaining orphaned sessions. A normal transport close supplies instance_id without expected_pid or observed_tokens and closes all sessions of that instance. Later session sets receive distinct request identities; previously confirmed outcomes replay without new mutations.

### Project pruning

`project.prune.plan` resolves one active project by ID or recorded path. It reports its ownership group, live resources, open agent sessions and an opaque plan token. `project.prune` requires the canonical owner ID and that token. The durable command verifies the same ordered, typed resource snapshot inside its write transaction; a changed plan is rejected with a stale revision conflict. Open agent sessions and invalid bindings block pruning. The controller's standalone memory session is not an active agent session. The original request result is replayed without repeating the mutation.

### Observation provenance filters

`observation.search` and `observation.list` accept an optional `provenance` object with the exact catalog identities `agent_id`, `source_kind_id`, `tool_id`, `model_id`, and `mcp_client_id`. Fields are conjunctive; omitted or empty fields impose no condition. The controller applies predicates before ranking, limits and pagination. Unknown attributes and malformed identities are rejected; an unknown but valid identity returns no matches. An effective filter excludes observations without provenance. Explicit `unknown` is a stored identity, not a substitute for missing metadata. Continuation cursors are bound to the effective filters. MCP `mem_search` accepts this object as a JSON string; `mem_list_observations` accepts it inside its existing structured input.
