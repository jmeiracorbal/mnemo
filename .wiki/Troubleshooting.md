# Troubleshooting

Start with read-only checks.


```bash
mnemo --version
mnemo controller status --json
mnemo setup status
mnemo doctor --agent=all --path=.
```


| Symptom | Inspect |
|---|---|
| Agent cannot find Mnemo | PATH and global setup status |
| Agent ignores memory | Project activation, canonical marker, tool profile and workspace |
| Controller unavailable | Controller phase and doctor output |
| Hook missing or untrusted | Agent-specific integration configuration |
| Update blocked by pending ACKs | Durable consumer progress and controller errors |
| Extension query rejected | Registered schema versions, indexed field, compatible type and operator |
| Project mismatch | Canonical marker and observation reference |

`mnemo doctor` also checks execution binding integrity through the managed controller. `mnemo doctor --fix` repairs managed integration state and invalid execution bindings when the existing canonical session is unambiguous, belongs to the same project and is not bound elsewhere. The durable repair changes only the binding, never existing memories or pending events. Unresolved bindings remain errors and require investigation. Do not edit the database or invent session identities. `mnemo controller restart` requests a verified managed restart.

If an update fails preflight, the prior installation is retained. Pending acknowledgement counters and stream sequence progress describe delivery state, not the number of memories lost. Do not purge a stream, force an ACK, remove an upgrade journal or manually replace a live database to clear the error.

When reporting a problem, include the installed version, OS, controller status and relevant error text. Remove private memory content and credentials. See [Recovery and lifecycle](Recovery-and-Lifecycle).
