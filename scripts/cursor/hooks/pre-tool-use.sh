#!/bin/bash
export MNEMO_AGENT="${MNEMO_AGENT:-cursor}"
export MNEMO_SOURCE="${MNEMO_SOURCE:-hook}"
# mnemo — preToolUse hook for Cursor.
# Cursor does not send its conversation identity to MCP servers. This hook
# attaches it to each session-associated mnemo tool call as a signed credential
# that the MCP server verifies. It never writes memory or sessions.
#
# Input and output are Cursor's preToolUse JSON; mnemo interprets them.
exec mnemo credential --agent=cursor
