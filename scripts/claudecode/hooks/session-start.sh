#!/bin/bash
export MNEMO_AGENT="${MNEMO_AGENT:-claudecode}"
export MNEMO_SOURCE="${MNEMO_SOURCE:-hook}"
# mnemo — SessionStart hook for Claude Code
# Claude Code passes hook input via stdin as JSON:
#   { "session_id": "...", "cwd": "..." }

HOOKS_DIR="$(dirname "$0")"

INPUT=$(cat)
SESSION_ID=$(echo "$INPUT" | mnemo json session_id 2>/dev/null)
CWD=$(echo "$INPUT" | mnemo json cwd 2>/dev/null)

[ -z "$SESSION_ID" ] && exit 0
[ -z "$CWD" ] && exit 0

PROJECT=$(mnemo projects id "$CWD")
STATUS=$?
case "$STATUS" in
  0) ;;
  3) exit 0 ;; # no marker: Mnemo is inactive for this workspace
  *) exit "$STATUS" ;;
esac

printf "\n[mnemo] MCP memory connection active (project: %s)\n" "$PROJECT"

CONTEXT=$(mnemo context "$PROJECT" 2>/dev/null)
if [ -n "$CONTEXT" ]; then
  printf "\n%s\n" "$CONTEXT"
fi

cat "${HOOKS_DIR}/session-start-protocol.md"

exit 0
