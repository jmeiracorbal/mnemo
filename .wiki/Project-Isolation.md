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
```


Review a plan before using `--yes` for a merge or rename. Renaming display metadata does not change identity. Deliberate project-level consolidation is distinct from an accidental cross-project observation update.

Local marker validation is a consistency boundary, not authentication. Knowing a project UUID does not establish authorization in an external service. Mnemo's local architecture does not depend on a cloud service.
