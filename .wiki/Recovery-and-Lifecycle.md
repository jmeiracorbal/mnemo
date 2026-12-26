# Recovery and lifecycle

One managed service per installation owns the controller. On Linux it uses systemd user services; on macOS it uses launchd. Manage it through Mnemo rather than launching a parallel writer.


```bash
mnemo controller status --json
mnemo controller start
mnemo controller restart
mnemo controller stop
```


## Configuration changes

The controller validates the desired configuration, compares a semantic fingerprint and activates a new generation only after validation. Registered extension schemas are installed at startup in one transaction. Historical schema versions remain immutable. The runtime state `controller.state.json` identifies the active endpoint, generation, phase and recovery progress. Clients do not infer the live endpoint from an unapplied TOML change.


```mermaid
stateDiagram-v2
    [*] --> Recovering
    Recovering --> Running: startup backlog processed
    Running --> Restarting: validated configuration change
    Restarting --> Recovering: new generation
    Running --> Stopping: service stop
    Recovering --> Stopping
    Stopping --> Stopped
    Stopped --> Recovering: start
    Recovering --> Failed: unrecoverable error
    Restarting --> Failed: activation failure
```


The diagram is a conceptual lifecycle, not an exhaustive transition table. Invalid desired configuration must not replace a valid running generation.

## Release update


```mermaid
flowchart TD
    A["Download and verify candidate"] --> B["Preflight: verify durable transport"]
    B --> C["Write fence and recovery journal"]
    C --> D["Stop controller and snapshot SQLite"]
    D --> E["Apply migrations and activate candidate"]
    E --> F{"Functional verification passes?"}
    F -->|Yes| G["Commit release transaction"]
    F -->|No| H["Restore prior executable and snapshot"]
    H --> I["Restart previous controller"]
    G --> J["Release maintenance fence"]
    I --> J
    J --> K["Resume retained deliveries"]
```


The durable upgrade journal defines the commit boundary. Before commit, interrupted updates restore the previous executable and the matching database recovery point. After commit, recovery must not replay an old snapshot over newly acknowledged data. A failed recovery keeps the write fence rather than accepting writes against uncertain state.

Pending and unacknowledged deliveries do not prevent an upgrade. Preflight checks durable stream configuration and retained transport identities; the maintenance fence and native service stop establish the SQLite writer boundary. Verification checks the new controller's read-only health after durable subscriptions start, without advancing the user queue during rollback. After commit or rollback, the resumed controller processes retained deliveries using the original identities and durable outcomes. Do not force acknowledgements or discard the queue. See [Troubleshooting](Troubleshooting).
