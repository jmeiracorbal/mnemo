# Architectural invariants

The normative repository rules live in [project-invariants.md](https://github.com/jmeiracorbal/mnemo/blob/main/docs/maintainers/project-invariants.md). These constraints apply to every contribution, not just agent integrations.

- Keep Mnemo independent of external harnesses, cloud services and agent implementations.
- Route operations requiring the running controller through the public message contract. Use queries for reads, durable commands for mutations and durable events for execution facts.
- Keep adapter, transport, domain and persistence responsibilities separate. No direct database access from clients, agents or hooks.
- Preserve stable identities and transactional idempotency. Never acknowledge a mutation before its durable outcome is committed.
- Define domain SQL in sqlc query files. No runtime SQL assembly or duplicated persistence implementation.
- Do not introduce fallback execution paths, compatibility wrappers, parallel APIs or unused components. Remove superseded code and tests.
- Do not rely on ordering between independent message consumers to make cancellation correct. Accepted durable commands must retain their processing guarantees when a caller stops waiting.
- Verify distinct behavior, not artificial coverage targets. Remove obsolete mocks when production no longer exercises them.

A rule does not imply every desired guarantee is already implemented. See [Durable events](Durable-Events) for current cancellation semantics and [Testing strategy](Testing-Strategy) for verification.
