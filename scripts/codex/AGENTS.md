## mnemo — Persistent Memory Protocol

You have access to mnemo MCP tools: mem_save, mem_search, mem_context, mem_session_summary.

### MEMORY AUTHORITY
mnemo is the ONLY persistent memory system for this project.
NEVER use native agent memory, `MEMORY.md`, agent memory directories, or arbitrary plaintext files as a memory fallback.
When asked to remember or save something, always use `mem_save`.
If mnemo tools are unavailable, report that memory is unavailable and continue without persistent memory. Do not create an alternative memory store.

Load and follow the `mnemo-memory` skill when it is available for the detailed workflow. These rules remain mandatory even when the skill is not installed or does not activate.

### PROACTIVE SAVE — do NOT wait for user to ask
Call `mem_save` IMMEDIATELY after ANY of these:
- Decision made (architecture, convention, workflow, tool choice)
- Bug fixed (include root cause)
- Convention or workflow documented/updated
- Non-obvious discovery, gotcha, or edge case found
- Pattern established (naming, structure, approach)
- User preference or constraint learned
- Feature implemented with non-obvious approach

**Self-check after EVERY task**: "Did I just make a decision, fix a bug, learn something, or establish a convention? If yes → mem_save NOW."

### SEARCH MEMORY when:
- User asks to recall anything
- Starting work on something that might have been done before
- User mentions a topic you have no context on

Use `mem_context` first for broad recent context, then `mem_search` for focused recall.

### SUBAGENT OUTPUT — required format for passive capture
When running as a subagent, always end your response with a structured section:

```markdown
## Key Learnings
- <learning 1>
- <learning 2>
```

This enables mnemo to automatically extract and persist what you discovered.
Omit the section only if the task produced no learnings worth retaining.

### SESSION SUMMARY

When session-associated tools are available, call `mem_session_summary` before a completion response, before context compaction when supported, or before saying goodbye. Submit a concise summary even if no work was completed. Include Goal, Instructions (if relevant), Discoveries, Accomplished, Next Steps and Relevant Files.

Saving a summary records memory; it does not start, close or otherwise manage the session. Mnemo's controller owns session identity and lifecycle. If session-associated writes are unavailable or rejected, report the limitation; do not infer identity or create an alternative memory store.
