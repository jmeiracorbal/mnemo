#!/bin/bash
export MNEMO_AGENT="${MNEMO_AGENT:-codex}"
export MNEMO_SOURCE="${MNEMO_SOURCE:-hook}"
# mnemo — SessionStart hook for Codex CLI
# Fires on session startup and resume.
#
# Input: {
#   "session_id": "...", "cwd": "...", "hook_event_name": "SessionStart"
# }
#
# Output: SessionStart plain-text context on success; JSON systemMessage on failure.

HOOKS_DIR="$(dirname "$0")"

# systemMessage is an agent-visible warning, not a successful context payload.
fail() {
  printf '{"continue":true,"systemMessage":"[mnemo] %s. Run mnemo doctor. Memory operation was not completed; do not use an alternative memory store."}\n' "$1"
  exit 0
}

INPUT=$(cat)
SESSION_ID=$(printf '%s' "$INPUT" | mnemo json session_id 2>/dev/null) || fail "Could not read hook session identity"
CWD=$(printf '%s' "$INPUT" | mnemo json cwd 2>/dev/null) || fail "Could not read hook workspace"

[ -n "$SESSION_ID" ] || fail "Hook did not supply a session identity"
[ -n "$CWD" ] || fail "Hook did not supply a workspace"

PROJECT=$(mnemo projects id "$CWD" 2>/dev/null)
STATUS=$?
case "$STATUS" in
  0) ;;
  3) printf '{"continue":true}\n'; exit 0 ;;
  *) fail "Project marker resolution failed (exit $STATUS)" ;;
esac

[ -n "$PROJECT" ] || fail "Project resolver returned no identity"
CONTEXT=$(mnemo context "$PROJECT" 2>/dev/null) || fail "Context retrieval failed (exit $?)"
PROTOCOL=$(cat "${HOOKS_DIR}/mnemo-protocol.md" 2>/dev/null) || fail "Session protocol is unavailable"

# Codex SessionStart accepts plain stdout as additional developer context.
# Do not hand-escape memory content into JSON.
printf '[mnemo] Memory context retrieved (project: %s)\n\n%s\n\n%s\n' "$PROJECT" "$CONTEXT" "$PROTOCOL"

exit 0
