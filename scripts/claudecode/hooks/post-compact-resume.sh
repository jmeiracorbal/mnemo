#!/bin/bash
# mnemo — PostCompact resume hook for Claude Code
# Fires when a new context window starts after compaction.
# Recover durable context; this hook does not persist the compacted summary.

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

CONTEXT=$(mnemo context "$PROJECT" 2>/dev/null) || fail "Context retrieval after compaction failed (exit $?)"
PROTOCOL=$(cat "${HOOKS_DIR}/post-compact-resume-protocol.md" 2>/dev/null) || fail "Compaction protocol is unavailable"

printf "\n[mnemo] Context restored after compaction (project: %s)\n" "$PROJECT"
printf '%s\n' "$PROTOCOL"

if [ -n "$CONTEXT" ]; then
  printf "\n%s\n" "$CONTEXT"
fi

exit 0
