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

## Cancellation and failures

A caller timeout can end the wait for a reply. Once a durable command is accepted, processing is independent of the caller; a timeout alone is not evidence that the mutation failed or was undone. Current query requests support cancellation of the local wait, not a guaranteed remote interruption of SQLite work. Do not promise distributed cancellation until its protocol guarantees are implemented.

Transient delivery failures may be retried. Upgrade preflight validates durable storage and transport identities without requiring all deliveries to be acknowledged. The write fence and stopped controller protect SQLite during replacement; the retained queue resumes after the release transaction. See [Recovery and lifecycle](Recovery-and-Lifecycle). Never delete pending messages just to clear an upgrade blocker.

Implementation: [internal/events](https://github.com/jmeiracorbal/mnemo/blob/main/internal/events), [operation catalog](https://github.com/jmeiracorbal/mnemo/blob/main/protocol/operations.go).
