---
name: mnemo-memory
description: ALWAYS ACTIVE when .mnemo exists — mnemo is the ONLY persistent memory for initialized projects. Never use MEMORY.md or native agent memory. Use for session start, compaction recovery, recalls, saves, and session summaries. Verify a valid .mnemo marker first.
---

# mnemo Memory

Use mnemo MCP tools to recover and persist project knowledge across sessions. Keep the always-active project instructions authoritative; this skill provides the detailed workflow.

## 1. Verify the project

Before any memory operation:

1. Use the actual absolute workspace supplied by the agent. Run `mnemo projects id <absolute-workspace>`; it resolves the Git root when applicable and validates `<root>/.mnemo` with a non-empty `id`.
2. On exit 0, use the returned ID as `project` in every project-scoped tool call.
3. For session-associated writes, supply the actual workspace as `directory`, not a guessed repository or session path. The adapter and controller resolve the session; never provide a Mnemo session ID.

Exit 3 means the project is intentionally inactive. Use `mnemo init` only if the user wants to activate it. Other exit codes, an invalid marker, a missing runtime carrier, or a failing hook or native extension are integration failures: report the specific failure and use the `mnemo-doctor` skill. A known agent without a verified native identity may only use its available read or independent curation tools. Do not retry through a different identity or transport. Never create `MEMORY.md`, write into an agent's native memory directory, or use arbitrary text files as a fallback.

### Troubleshoot integration

When mnemo appears misconfigured, unavailable, or inconsistent with the project marker, prefer the read-only diagnostic command before guessing:

```bash
mnemo doctor --path=<root>
mnemo doctor --json --path=<root>
```

Use the output to distinguish an inactive project from invalid identity, PATH, stale managed hooks/extensions or skills, missing MCP configuration, or an unavailable controller. An empty successful memory query is not an error. A failed operation is not an empty result or confirmed delivery. A publication timeout can leave delivery unconfirmed; never automatically replay a mutation with a new request ID. Follow `mnemo-doctor` for diagnosis and approved repair. Inspect its `durable_deliveries` check to distinguish recorded permanent rejections from pending dependency or transient failures. An empty recorded-failure list is not proof of delivery. The controller, not the agent, resolves retained deliveries. Do not repair global setup automatically unless the user explicitly asks for setup or install changes.

### Database upgrade recovery

The controller owns normal storage access. CLI commands, hooks and MCP/native tools do not open SQLite to bypass it. A migration or schema error requires diagnosis through the managed repair workflow, not an alternative storage path.

If a mnemo command or MCP tool reports that the database requires migration, is dirty, is ahead of the bundled migrations, or has an inconsistent schema:

1. Run `mnemo db migrate --check` to inspect the state without writing.
2. If the state only shows pending bundled migrations, follow `mnemo-doctor` and use the supported migration command only with the user's approval. Retry read-only operations after successful repair; do not blindly repeat an unconfirmed mutation.
3. If the state is dirty, ahead, or inconsistent, stop and report the exact diagnostic instead of editing SQLite manually.

Never add ad hoc DDL or direct SQLite repairs in an agent workflow; schema changes must come from bundled mnemo migrations.

### Version update notice

Do not treat this skill as the update mechanism. Released mnemo binaries own
version detection, confirmation, download and installation.

When an interactive mnemo CLI call prints `[mnemo] update available`, tell the
user the installed and latest versions. If mnemo prompts `Update now? [y/N]`,
let the user answer the prompt. If the command is not currently prompting and
the user explicitly approves an update, run `mnemo update` or
`mnemo update --yes --agent=all`, then tell the user to restart active agent
sessions so they reload the refreshed binary, hooks, MCP config and skills.
After restart, retry the original mnemo command or diagnostic.

Remember that `mnemo update` updates the mnemo binary and mnemo-owned agent
integration files only; it does not update Claude Code, Codex, Cursor or other
agent applications themselves. Do not update mnemo silently, and do not run
update checks from MCP, hooks, or JSON-output paths.
`mnemo update --prerelease` opts into published alpha and beta releases; use it
only when the user explicitly requests a prerelease. Binaries older than
`v1.0.0-alpha.2` do not support that flag and require a pinned installer.

## 2. Recover relevant context

- At session start, resume, or after compaction, call `mem_context` before significant work.
- When the user asks to recall past work, call `mem_context` first, then `mem_search` with focused keywords.
- Use `mem_get_observation` when a search result is truncated or the full record matters.
- Search proactively when beginning work that may have prior decisions or when an unfamiliar topic may have been discussed before.

After compaction, persist the compacted summary with `mem_session_summary` before recovering context if the active hook instructions require it.

## 3. Save important knowledge

Call `mem_save` immediately after:

- architecture or design decisions;
- completed bug fixes, including root cause;
- conventions, workflows, or configuration changes;
- non-obvious discoveries and edge cases;
- stable user preferences or constraints;
- meaningful file-structure or integration changes.

Use:

- a short searchable title;
- the most specific type available;
- structured `What`, `Why`, `Where`, and optional `Learned` content;
- concise, relevant tags;
- `scope=project` unless the memory genuinely applies across projects.

For an evolving topic, call `mem_suggest_topic_key` and reuse the returned key. Use `mem_update` only when correcting a known observation by its canonical `mnemo://<project-id>/observations/<sync-id>` reference; local SQLite IDs are not public. Do not save routine progress, guesses, or information already obvious from the code.

When the user explicitly asks to remember something, use `mem_save` if the integration supports session-associated writes. Otherwise report that saving is unavailable.

## 4. Capture delegated work

When acting as a subagent, end useful output with:

```markdown
## Key Learnings
- <durable learning>
```

Omit the section only when no durable learning was produced. This supports passive capture by mnemo hooks.

## 5. Submit a session summary

If session-associated tools are available, before any response that signals completion or goodbye, call `mem_session_summary` with:

```markdown
## Goal
<session objective>

## Instructions
<stable user constraints, if any>

## Discoveries
- <non-obvious finding>

## Accomplished
- <completed work>

## Next Steps
- <remaining work>

## Relevant Files
- <path and role>
```

Keep the summary concise but sufficient for another agent to resume the work. Submitting a summary does not close the session; the controller owns the session lifecycle. If session-associated writes are unavailable or rejected, report the limitation instead of inventing an identity or another store.
