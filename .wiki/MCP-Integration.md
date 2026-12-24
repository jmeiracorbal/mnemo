# MCP integration

Mnemo provides an stdio MCP server. The server translates tool calls to the public controller contract; it does not open SQLite.


```bash
mnemo mcp --tools=agent
mnemo setup print-config codex
```


The `agent` profile contains tools for coding-session memory workflows; `admin` contains curation and inspection tools. Individual names or profiles may be selected in a comma-separated list. Use `all` for the complete registry. The [profile definitions](https://github.com/jmeiracorbal/mnemo/blob/main/internal/mcp/profiles.go) are authoritative.

| Task | Tools |
|---|---|
| Save and retrieve | mem_save, mem_search, mem_get_observation, mem_context |
| Enumerate | mem_list_observations |
| Summarize and capture | mem_session_summary, mem_save_prompt, mem_capture_passive |
| Curate | mem_update, mem_merge_tags, mem_delete |
| Discover and inspect | mem_current_project, mem_list_tags, mem_tag_stats, mem_related_tags, mem_doctor |

This is a usage grouping, not a second registry. Tool schemas describe required arguments.

For writes, provide the canonical project ID and directory. Use `mem_current_project` to resolve identity. The runtime resolves native execution context and the controller creates and closes sessions; agents submit summaries, not explicit session start/end calls.

`mem_context(limit)` bounds recent observations, not the session or prompt sections. Omitted or non-positive integers use the configured maximum; a larger positive value is capped. `mem_update`, `mem_delete` and `mem_merge_tags` require a validated workspace. Exact and strict writes require explicit stable request IDs. See [Observation extensions](Observation-Extensions).
