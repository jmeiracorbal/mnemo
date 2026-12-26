---
name: mnemo-doctor
description: Diagnose and repair the mnemo installation. ALWAYS use when a mnemo MCP tool (mem_*) is missing, duplicated or failing, when a mnemo hook reports an error, when `mnemo doctor` reports warnings or errors, or after installing or upgrading mnemo. Repairs go through `mnemo doctor --fix`; never edit agent configuration by hand.
---

# mnemo Doctor

mnemo configures each agent from the installed binary: global instructions,
the MCP server, hooks and skills. `mnemo doctor` checks that configuration and
`mnemo doctor --fix` restores it. Doctor also checks persisted execution-to-session associations through the controller. This skill is independent from
`mnemo-memory`; use `mnemo-memory` for normal context recovery and saves.

## When to use

- A `mem_*` tool is unavailable, appears twice, or fails with a configuration
  or controller error.
- A mnemo hook or native extension reports a failure, a required event map cannot load, delivery is unconfirmed, or session context from mnemo is missing.
- After installing or upgrading mnemo, or when the user asks whether mnemo is
  working.

## Workflow

1. Run `mnemo doctor` from the project directory. Add `--agent=<agent>` to
   limit the report to the current agent (`claudecode`, `codex`, `cursor`,
   `opencode`, `pi`).
2. Read every `warning` and `error`. Distinguish an inactive project from a
   malformed marker, an unavailable controller, stale managed runtime files or
   skills, and incorrect skill links. A `fix:` line identifies a supported
   repair. An unresolved execution binding is an error, not a healthy
   installation. Failed or unconfirmed event delivery is not proof of rollback;
   do not replay mutations or force acknowledgments.
3. With the user's approval, run `mnemo doctor --fix` (with the same
   `--agent` if you used it). It
   removes legacy mnemo plugins through the agent's own CLI and restores the
   mnemo configuration, hooks, extensions and skills from the installed binary
   for the affected agents through setup refresh. It also repairs invalid execution
   bindings only when an existing, unambiguous canonical session belongs to the
   same active project, is not bound elsewhere, and has no orphaned children to move. It is safe to run repeatedly.
   For unresolved bindings, present the exact impact and eligible destinations
   from `mnemo doctor --json`. Ask the user to integrate, delete, or cancel.
   Never select a destination or confirm deletion for the user. After explicit
   confirmation submit `mnemo doctor --fix --json --resolution='<JSON>'`, using
   the reported `project_id`, `execution_key`, `plan_token`, the chosen `action`
   (`integrate` or `delete`), and `target_session_id` only for integration.
   A changed plan (including replaced children with unchanged counts) requires fresh
   diagnosis and confirmation. Offer only the eligible destinations reported by
   the controller; never select a generic protocol session or a live unrelated MCP
   session. Historical sessions remain closed when delayed start events arrive.
4. Run `mnemo doctor` again and report the final status to the user.
5. If the MCP server, hooks, extensions or skills changed, tell the user to
   restart the agent session so it loads them. Never report recovery solely
   because repair returned successfully; check doctor again and distinguish
   installation health from the outcome of an earlier unconfirmed write.

## Rules

- Never edit `.claude.json`, `settings.json`, `config.toml`, `hooks.json` or
  plugin registries by hand to make mnemo work. Use `mnemo doctor --fix` or
  `mnemo setup refresh`.
- Never edit SQLite, move observations between projects or invent a session
  identity. A confirmed deletion retires the execution, removes its invalid
  binding, soft-deletes proven orphaned children and records discards of pending
  and future events. Valid sessions and memories in other projects remain intact.
  Do not purge streams or force acknowledgments. Explain remaining unresolved
  bindings and never claim that a cancelled or failed resolution succeeded.
- Never create an alternative memory store while mnemo is broken. Report that
  persistent memory is unavailable and continue without it.
- If `--fix` cannot finish (for example, the agent CLI it needs is not on
  `PATH`), show the user the exact command from the `fix:` line instead of
  improvising another repair.
- A missing `.mnemo` marker is not an installation problem: the project is not
  initialized. Suggest `mnemo init` only when the user wants mnemo in it.
