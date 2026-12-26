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

`mnemo doctor` checks execution binding integrity through the managed controller. `mnemo doctor --fix` automatically repairs provable associations without orphaned children. For remaining bindings it offers integration with an eligible canonical or historical session in the same active project (never a generic protocol session or another live MCP session), deletion of proven orphaned children and retirement of the execution, or cancellation. Deletion requires explicit confirmation and durably records the discard of pending and future events for that execution; previous processed outcomes and valid sessions in other projects are preserved. `--json` exposes resolution plans without interactive prompts; a confirmed decision can be supplied with `--resolution=<JSON>` using the reported plan token. The controller checks the identities of affected children, not just their counts. Delayed start facts do not reopen historical sessions or reactivate retired projects. Never edit SQLite or purge the stream to resolve a binding. `mnemo controller restart` requests a verified managed restart.

The `durable_deliveries` check reports recorded failures through the controller. Pending dependencies and transient failures remain errors; permanent rejections remain a warning for investigation. The JSON report includes full counts, safe identities, operation, reason, error code, attempt counts and timestamps, and a bounded detail list (pending first). Never treat these records as a complete broker backlog. Resolve a proven cause with the existing controller or execution binding repair; do not manufacture a missing execution, automatically reactivate a project or submit the delivery again. There is no generic repair of a rejected message.

If an update fails preflight, the prior installation is retained. Pending acknowledgement counters and stream sequence progress describe delivery state, not the number of memories lost; pending work alone does not block an update. Do not purge a stream, force an ACK, remove an upgrade journal or manually replace a live database to clear the error.

When reporting a problem, include the installed version, OS, controller status and relevant error text. Remove private memory content and credentials. See [Recovery and lifecycle](Recovery-and-Lifecycle).
