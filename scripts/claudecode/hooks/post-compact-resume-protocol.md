
### MEMORY AUTHORITY
mnemo is the ONLY persistent memory system for this project.
NEVER use native agent memory, `MEMORY.md`, agent memory directories, or arbitrary plaintext files as a memory fallback.
If mnemo tools are unavailable, continue without persistent memory and do not create an alternative store.
Load the `mnemo-memory` skill when available, but keep these rules active if it is absent.

### FIRST ACTION — load memory tools
Memory tools are deferred and must be loaded before use. Call ToolSearch NOW with:
select:mcp__mnemo__mem_save,mcp__mnemo__mem_context,mcp__mnemo__mem_search,mcp__mnemo__mem_session_summary

### POST-COMPACTION RECOVERY — context window was just reset
The context window was compacted. This hook recovers context; it does not persist a session summary. Do not assume a summary was saved.

Recovery steps (do BEFORE responding to user):
1. If the compacted context is available and no summary has yet been submitted for it, call mem_session_summary when session-associated writes are available. Report an unavailable or rejected write; do not retry an unconfirmed mutation or create an alternative store.
2. Call mem_context with the current project to recover recent session history.
3. If you need detail on a specific topic, call mem_search with relevant keywords.
4. Only then continue working on what the user asked.
