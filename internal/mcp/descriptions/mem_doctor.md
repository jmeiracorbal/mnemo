Run mnemo integration diagnostics for the current workspace. Returns the same structured report as `mnemo doctor --json`, including MCP setup, hooks, project marker, competing memory surfaces, store health, and execution binding integrity. This tool is read-only. Use `mnemo doctor --fix` for supported repairs; unresolved bindings must not be guessed or edited directly.

Use when memory tools seem unavailable, `.mnemo` exists but context is empty, or you need to explain setup gaps to the user.
