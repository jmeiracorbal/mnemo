#!/bin/bash
# mnemo — PreToolUse hook for Claude Code
# Capa-1 deterministic guardrail: blocks mnemo write tools before any MCP call
# is attempted when the current directory has no .mnemo marker or its project
# id does not match the tool call's project argument.

INPUT=$(cat)
TOOL_NAME=$(echo "$INPUT" | mnemo json tool_name 2>/dev/null)

case "$TOOL_NAME" in
  mcp__mnemo__mem_save|\
  mcp__mnemo__mem_save_prompt|\
  mcp__mnemo__mem_session_summary|\
  mcp__mnemo__mem_capture_passive)
    ;;
  *)
    exit 0
    ;;
esac

CWD=$(echo "$INPUT" | mnemo json cwd 2>/dev/null)
PROJECT_ARG=$(echo "$INPUT" | mnemo json tool_input project 2>/dev/null)

deny() {
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}\n' "$1"
  exit 0
}

if [ -z "$CWD" ] || [ -z "$PROJECT_ARG" ]; then
  deny "mnemo: explicit workspace and project are required."
fi

MARKER_ID=$(mnemo projects id "$CWD" 2>/dev/null)
case "$?" in
  0) ;;
  3) deny "mnemo: project not initialized; run mnemo init." ;;
  *) deny "mnemo: project marker unavailable or invalid; run mnemo doctor." ;;
esac

if [ "$MARKER_ID" != "$PROJECT_ARG" ]; then
  deny "mnemo: project id mismatch with the authoritative workspace marker."
fi

exit 0
