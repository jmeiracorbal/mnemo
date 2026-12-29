# Architectural invariants

The normative repository rules live in [project-invariants.md](https://github.com/jmeiracorbal/mnemo/blob/main/docs/maintainers/project-invariants.md). These constraints apply to every contribution, not just agent integrations.

- Keep Mnemo independent of external harnesses, cloud services and agent implementations.
- Route operations requiring the running controller through the public message contract. Use queries for reads, durable commands for mutations and durable events for execution facts.
- Keep adapter, transport, domain and persistence responsibilities separate. No direct database access from clients, agents or hooks.
- Keep execution namespaces and historical message identities immutable during consolidation. Persist explicit, flat ownership relations transactionally; never infer or reactivate a retired project.
- Separate read and write data-access contracts from the common transaction lifecycle. Neither capability exposes completion; only the manager owns commit and rollback. Read dispatch exposes neither write-domain methods nor unrestricted SQL queries. Durable savepoints use fixed scopes and propagate transaction-control failures separately from domain outcomes.
- Preserve stable identities and transactional idempotency. Never acknowledge a mutation before its durable outcome is committed.
- Define domain SQL in sqlc query files. No runtime SQL assembly or duplicated persistence implementation.
- Do not introduce fallback execution paths, compatibility wrappers, parallel APIs or unused components. Remove superseded code and tests.
- Do not rely on ordering between independent message consumers to make cancellation correct. Accepted durable commands must retain their processing guarantees when a caller stops waiting.
- Verify distinct behavior, not artificial coverage targets. Remove obsolete mocks when production no longer exercises them.

A rule does not imply every desired guarantee is already implemented. See [Durable events](Durable-Events) for current cancellation semantics and [Testing strategy](Testing-Strategy) for verification.
- Pure topic, tag and learning rules live in `internal/domain`; their consumers use that package directly. Do not duplicate normalization or import persistence merely to compute suggestions.
- Production dependency boundaries are enforced by `TestComponentDependencies` in the ordinary Go test suite. Domain and protocol remain transport-independent; Store does not import adapters, client or transport; public client and controller do not import concrete persistence or integrations. Adapters use the public client, not direct persistence or broker APIs. Shared argument parsing remains independent of transport and storage.

Topic and tag suggestions must validate and redact private regions in every input field before classification or token extraction. The domain owns paired-marker redaction; the protocol maps privacy failures and prepares declared JSON content using that same rule. MCP save feedback uses public title/type and prepared JSON content without changing the original durable request. Ambiguous regions produce no suggestions.
