# Project isolation

Project identity is the canonical `id` in the workspace's `.mnemo` marker. New markers use random UUIDs; moving a workspace does not change its identity. A path is workspace metadata, not identity.

`mnemo init` adds `/.mnemo` to the project's ignore rules and rejects a marker already tracked by Git. It does not stage files or modify existing Git history. Do not commit the marker or manufacture an identity from a directory name.


```mermaid
flowchart TD
    A["Agent mutation"] --> B["Project and workspace directory"]
    B --> C{"Matching .mnemo marker?"}
    C -->|No| X["Reject"]
    C -->|Yes| D{"Reference belongs to project?"}
    D -->|No| X
    D -->|Yes| E["Public durable command"]
    E --> F["Controller"]
    F --> G["Project-scoped persistence"]
```


MCP writes require canonical project and directory. Update and delete validate both the marker and the observation's reference. Tag merge requires a project and applies only to its live observations and sessions. Pi uses its validated workspace project; a foreign update is rejected.

Read operations can be explicitly project-scoped. Some public queries allow an omitted project for installation-wide administration; this is intentional and not a remote access-control mechanism. Always supply a project when the caller's task is project-specific.

## Project administration


```bash
mnemo projects list
mnemo projects merge --from=SOURCE --to=TARGET --dry-run
mnemo projects rename --id=PROJECT --name=NAME --dry-run
mnemo projects prune --id=PROJECT --dry-run
```


Review a plan before using `--yes` for a merge or rename. Renaming display metadata does not change identity. Deliberate project-level consolidation is distinct from an accidental cross-project observation update.

## Consolidation and ownership

Consolidating a source project into an active destination retires the source as an independent project. The explicit persisted relation maps the original namespace directly to its current owner. Later consolidations retarget all prior namespaces in the same transaction, without chains. Workspace markers, native execution keys, session IDs, observation sync IDs and historical message IDs are not rewritten.

Project-scoped memory requests and resource references resolve through this relation. A request using the original namespace can still address consolidated memory. Unrelated projects remain isolated. The controller checks workspace/reference ownership through `project.ownership.check`; adapters validate the workspace marker but do not infer ownership. Ownership groups only merge, never split. The mutation still checks the referenced resource in its transaction. Superseding a memory with another reference to the same observation returns `invalid_request`, including when the two references use different consolidated namespaces. Replaying the rejected command returns its recorded outcome.

The source disappears from project listings and cannot be reactivated by a later event or initialization. Explicit merges and legacy identity migration use one transactional ownership transition. Conflicting open transport-only session identities, overlapping topic identities and invalid execution bindings in the affected ownership groups block the consolidation rather than choosing an arbitrary winner. Existing inactive projects without a recorded relation are not assigned an inferred destination.

Local marker validation is a consistency boundary, not authentication. Knowing a project UUID does not establish authorization in an external service. Mnemo's local architecture does not depend on a cloud service.

### Transport-only session uniqueness

A caller without a native execution identity resolves at most one open, non-deleted transport-only session for the pair of current project owner and MCP instance ID. Independent native executions can share a transport without sharing sessions. The durable command transaction reserves its write before reading session ownership; lookup and insertion run in that same transaction. Concurrent requests with different logical request IDs must converge on the same transport-only session. Consolidation must reject conflicting open transport-only sessions, and a new resolution after closure must not reuse a closed session. Replaying a previously committed request still returns its original outcome.

## Project pruning

A confirmed prune retires the active owner and its consolidated namespaces. It does not infer a target from missing directories or inactivity. The controller retires execution bindings and logically deletes sessions, observations, prompts, tags and reviews in one command transaction; extension index entries are removed. A permanent retirement marker for each namespace preserves the ownership boundary and causes its future events to be recorded as discarded without reconstructing the ownership group. Previously committed command and event outcomes remain intact. Normal reads and new portable exports omit the pruned memory. This is logical removal, not secure erasure of SQLite files or existing backups.
