# CLI reference

Use `mnemo --help` and the help for a subcommand to inspect the installed binary's supported arguments. The command tree is defined in [root.go](https://github.com/jmeiracorbal/mnemo/blob/main/cmd/mnemo/root.go).

| Task | Command |
|---|---|
| Activate project | `mnemo init --agent=all` |
| Search | `mnemo search "query" --project=PROJECT` |
| Read by reference | `mnemo get mnemo://PROJECT/observations/SYNC_ID` |
| Build context | `mnemo context PROJECT` |
| Enumerate | `mnemo memories list --project=PROJECT` |
| Review | `mnemo memories review --project=PROJECT` |
| Consolidate topics (plan) | `mnemo memories consolidate-topic --from=TOPIC --to=TOPIC --project=PROJECT --dry-run` |
| List projects | `mnemo projects list` |
| Plan project pruning | `mnemo projects prune --id=PROJECT --dry-run` |
| Read workspace project ID | `mnemo projects id /absolute/workspace` |
| Inspect schemas | `mnemo extensions list` |
| Inspect installation | `mnemo doctor --agent=all --path=.` |
| Sign a hook tool call (used by agent hooks) | `mnemo credential --agent=AGENT` |
| Controller status | `mnemo controller status --json` |
| Transfer archive | `mnemo export FILE` / `mnemo import FILE` |
| Check update | `mnemo update --check` |

`mnemo memories list` opens interactive structured filtering when run without arguments in a terminal. Flags also support deterministic enumeration and pagination. See [Observation extensions](Observation-Extensions) for examples.

Administrative project and topic merges accept a dry-run plan and explicit `--yes` for execution. Use the canonical project and observation identities. Consolidation preserves original namespace references and active execution identities. It rejects ownership conflicts rather than merging ambiguous sessions or topic keys; see [Project isolation](Project-Isolation). Offline database maintenance is guarded; see [Storage and migrations](Storage-and-Migrations).

The project ID command reads the canonical `.mnemo` marker without contacting the controller. It requires an existing absolute workspace directory and exits with status 3 if the project is not initialized. Invalid workspaces and malformed markers are errors; it never derives an ID from the directory.

Project pruning is explicit and applies to one active ownership group. Use `--dry-run` to inspect its impact. `--yes` authorizes pruning the current plan; the CLI obtains and submits its token automatically. Open agent sessions or a state change between planning and execution cause the command to fail. The command retires local Mnemo memory, not workspace files or Git repositories.

### Provenance filters

Both search and structured listing accept exact catalog identities using `--agent`, `--source`, `--tool`, `--model` and `--mcp-client`.

```bash
mnemo memories list --project=PROJECT --agent=cursor --source=mcp --json
mnemo search "architecture" --project=PROJECT --agent=claudecode
```

All supplied filters must match. Observations without stored provenance are excluded by an effective filter. An explicit `unknown` matches only that stored identity, not absent metadata. Unrecognized identities return no results.
