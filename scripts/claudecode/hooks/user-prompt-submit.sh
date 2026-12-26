#!/bin/bash
# mnemo — UserPromptSubmit hook for Claude Code
# Re-emits deferred tool loading on the first user message and periodic save nudges.
#
# Input: {
#   "session_id": "...", "cwd": "...", "prompt": "...",
#   "hook_event_name": "UserPromptSubmit"
# }

HOOKS_DIR="$(dirname "$0")"

fail() {
  printf '[mnemo] %s. Run mnemo doctor. Memory operation was not completed; do not use an alternative memory store.\n' "$1" >&2
  exit 1
}

INPUT=$(cat)
SESSION_ID=$(printf '%s' "$INPUT" | mnemo json session_id 2>/dev/null) || fail "Could not read hook session identity"
CWD=$(printf '%s' "$INPUT" | mnemo json cwd 2>/dev/null) || fail "Could not read hook workspace"

[ -z "$SESSION_ID" ] && fail "Hook did not supply a session identity"
[ -z "$CWD" ] && fail "Hook did not supply a workspace"

PROJECT=$(mnemo projects id "$CWD" 2>/dev/null)
STATUS=$?
case "$STATUS" in
  0) ;;
  3) exit 0 ;; # no marker: Mnemo is inactive for this workspace
  *) fail "Project marker resolution failed (exit $STATUS)" ;;
esac
[ -n "$PROJECT" ] || fail "Project resolver returned no identity"

STATE_DIR="${XDG_STATE_HOME:-$HOME/.local/state}/mnemo/user-prompt"
mkdir -p "$STATE_DIR" 2>/dev/null || fail "Could not create prompt reminder state directory"
STATE_FILE="${STATE_DIR}/${SESSION_ID}"
NOW=$(date +%s)

PROMPT_COUNT=0
LAST_NUDGE=0
if [ -f "$STATE_FILE" ]; then
  # shellcheck disable=SC1090
  read -r PROMPT_COUNT LAST_NUDGE < "$STATE_FILE" 2>/dev/null || fail "Could not read prompt reminder state"
  [[ "$PROMPT_COUNT" =~ ^[0-9]+$ && "$LAST_NUDGE" =~ ^[0-9]+$ ]] || fail "Invalid prompt reminder state"
fi
PROMPT_COUNT=$((PROMPT_COUNT + 1))

OUTPUT=""
if [ "$PROMPT_COUNT" -eq 1 ]; then
  OUTPUT=$(cat "${HOOKS_DIR}/session-start-protocol.md" 2>/dev/null) || fail "Session protocol is unavailable"
elif [ "$((NOW - LAST_NUDGE))" -ge 900 ]; then
  LAST_NUDGE=$NOW
  OUTPUT="[mnemo] Reminder: call mem_save after significant decisions, fixes, or discoveries in this session."
fi

printf '%s %s\n' "$PROMPT_COUNT" "$LAST_NUDGE" > "$STATE_FILE" || fail "Could not update prompt reminder state"

if [ -n "$OUTPUT" ]; then
  printf '%s\n' "$OUTPUT"
fi

exit 0
