# Durable event controller

The controller is an installation-wide local service. It hosts NATS JetStream and owns the normal access path to SQLite. Durable publishers and subscribers use `go-events`; queries use NATS request/reply.

## Delivery kinds

| Kind | Transport | Identity and completion |
|---|---|---|
| Query | Core NATS request/reply | Response correlated with request; not a durable command |
| Command | JetStream command stream | Stable request ID; outcome persisted with the mutation |
| Event | JetStream event stream | Stable event ID; application and processed marker commit together |


```mermaid
sequenceDiagram
    participant C as Client
    participant J as JetStream
    participant K as Controller
    participant S as Store / SQLite
    C->>J: Publish durable command (request ID)
    J-->>C: Publish acknowledgement
    J->>K: Deliver command
    K->>S: Apply command transaction
    S-->>K: Committed result
    K-->>C: Reply
    K->>J: ACK delivery
    Note over J,S: Redelivery returns the committed result without repeating the mutation
```


A publish acknowledgement is not proof that the domain write has completed. An acknowledged response can be lost. Retry a logical command with the original request ID and identical input; using a fresh ID denotes another command. The controller stores the result and a fingerprint, and rejects incompatible reuse.

## Agent execution events

Adapters provide the real native execution identity, the canonical project and event data. The controller derives the execution key and binds it to its own session. An event must keep its identity on retry. Hooks never generate Mnemo session IDs or write SQLite.

Tool results, file changes and commits use the same transactional observation creation and capture policy as ordinary memory. Each distinct event creates a distinct observation, even when the content matches another event. The processed event marker and observation commit together; replay does not repeat the write. Event observations retain project ownership and record `durable_event` provenance, using the supplied agent identity when present and the tool identity for tool-result facts. Capture redacts private regions (including escaped JSON string values), rejects ambiguous delimiters or private JSON keys, and applies the ordinary content limit with its explicit truncation marker. Capture content is text; an oversized JSON payload is not an exact JSON document after truncation. Invalid observation content is durably rejected; dependency and persistence failures retain their existing redelivery semantics. Prompts share the same content preparation. Sync identifier generation failures abort the transaction and leave durable deliveries pending; they never substitute a timestamp-based identifier. Passive capture checks duplicates against the prepared content in its session's project, not the unredacted input or other projects. Only the final learning section is eligible for extraction, with numbered and bullet items handled by one parser.

## Project consolidation

Execution identity remains in the original project namespace, including the project component of the deterministic native execution key. The session's current owner is resolved using the persisted consolidation relation. A delayed start, tool result, close or other fact continues to address the original execution after its project has been consolidated. Existing bindings, retired-execution identities, processed-message records and original fingerprints are not rewritten.

Queued commands resolve current ownership only when applying their original payload. A committed result is replayed unchanged, including any original resource reference; the controller resolves that reference through the ownership relation. The broker and `go-events` know nothing about consolidation. No queue drain, purge, payload rewrite, extra subscription or timestamp comparison is required.

## Cancellation and failures

A caller timeout can end the wait for a reply. Once a durable command is accepted, processing is independent of the caller; a timeout alone is not evidence that the mutation failed or was undone. Query deadlines are carried to the controller-owned request context and its SQLite operations. Controller shutdown cancels that context. The `deadline_exceeded` and `canceled` protocol error codes retain the same Go `errors.Is` semantics as local context errors, irrespective of which side detects expiration first. Manual caller cancellation stops the local wait but does not guarantee remote interruption before the transmitted deadline or controller shutdown. There is no distributed cancellation side channel.

Mnemo owns the canonical `protocol.Event`, event payload contracts, classification and domain outcomes. `Event.ResolveExecutionKey` validates and resolves the identity of a received fact using the domain constructor, independently of adapter registration. Store applies the same contract to every durable fact before writing; the broker boundary decodes the wire envelope and checks the delivery ID and subject. The health probe is validated by the same identity contract but does not write memory. The durable wire envelope retains its existing field names (`project` and `agent`) and exact encoding for already stored deliveries; public Event JSON uses `project_id` and `agent_id`. This is a serialization boundary, not a second domain event. Fingerprints always use the original delivery bytes. `go-events` treats the payload as opaque and acknowledges only completed handlers; its transport contracts do not contain Mnemo rules.

| Classification | Domain disposition | Delivery |
|---|---|---|
| Permanent | Persist rejection before completion | ACK after commit |
| Dependency | Roll back partial effects and record missing/invalid dependency | Original message remains pending |
| Transient | Roll back partial effects and record processing failure when persistence permits | Original message remains pending |

The durable failure record uses the delivery identity and fingerprint of the original encoded bytes. It contains safe metadata only, not a second copy of the message or an alternate queue. Successful redelivery clears the pending failure in the domain transaction; permanent rejections are retained. The logical request/event idempotency ledgers remain authoritative. If the diagnostic transaction cannot commit, the handler cannot authorize acknowledgment.

`delivery.failures.check` is a read-only Mnemo query. It reports complete counts by classification and up to 100 recorded failures (pending first, with explicit truncation). Attempts count committed processing attempts, not broker delivery counters. `mnemo doctor` and `mem_doctor` expose this snapshot; pending failures are errors and permanent-only history is a warning. A healthy snapshot does not prove that no deliveries are pending or unconfirmed. `doctor --fix` reuses existing execution binding and installation repairs; it does not purge, acknowledge, replay or delete delivery records.

Upgrade preflight validates durable storage and transport identities without requiring all deliveries to be acknowledged. The write fence and stopped controller protect SQLite during replacement; the retained queue resumes after the release transaction. See [Recovery and lifecycle](Recovery-and-Lifecycle). Never delete pending messages just to clear an upgrade blocker.

Implementation: [internal/events](https://github.com/jmeiracorbal/mnemo/blob/main/internal/events), [operation catalog](https://github.com/jmeiracorbal/mnemo/blob/main/protocol/operations.go).
