#!/bin/bash
export MNEMO_AGENT="${MNEMO_AGENT:-cursor}"
export MNEMO_SOURCE="${MNEMO_SOURCE:-hook}"
# mnemo — beforeSubmitPrompt hook for Cursor 2.6+
# Fires before every prompt and injects project context. No session mutation.
#
# Input: {
#   "conversation_id": "...", "generation_id": "...", "prompt": "...",
#   "workspace_roots": ["..."], "transcript_path": null|"...",
#   "hook_event_name": "beforeSubmitPrompt"
# }

fail() {
  printf '[mnemo] %s. Run mnemo doctor. Memory operation was not completed; do not use an alternative memory store.\n' "$1" >&2
  exit 1
}

INPUT=$(cat)
WORKSPACE=$(printf '%s' "$INPUT" | mnemo json workspace_roots 0 2>/dev/null) || fail "Could not read hook workspace"
PROMPT=$(printf '%s' "$INPUT" | mnemo json prompt 2>/dev/null) || fail "Could not read hook prompt"

# Only an explicitly supplied workspace may select a project.
[ -z "$WORKSPACE" ] && exit 0
PROJECT=$(mnemo projects id "$WORKSPACE" 2>/dev/null)
STATUS=$?
case "$STATUS" in
  0) ;;
  3) exit 0 ;;
  *) fail "Project marker resolution failed (exit $STATUS)" ;;
esac
[ -n "$PROJECT" ] || fail "Project resolver returned no identity"

# Retrieve project context without publishing a guessed session identity.
CONTEXT=$(mnemo context "$PROJECT" 2>/dev/null) || fail "Context retrieval failed (exit $?)"
SEARCH_RESULTS=""

# Prompt-specific search: only if prompt has meaningful content (>20 chars)
PROMPT_LEN=${#PROMPT}
if [ "$PROMPT_LEN" -gt 20 ]; then
  SEARCH_QUERY=$(printf '%s' "$PROMPT" | cut -c1-100)
  SEARCH_RESULTS=$(mnemo search "$SEARCH_QUERY" --project="$PROJECT" --limit=3 2>/dev/null) || fail "Prompt memory search failed (exit $?)"
fi

printf "\n[mnemo] Project context (%s). Session-associated MCP writes require the native identity from the per-call hook.\n" "$PROJECT"
if [ -n "$CONTEXT" ]; then
  printf "\n%s\n" "$CONTEXT"
fi
if [ -n "$SEARCH_RESULTS" ] && ! printf '%s\n' "$SEARCH_RESULTS" | grep -q "^No memories found"; then
  printf "\n[mnemo] Relevant memories for this prompt:\n%s\n" "$SEARCH_RESULTS"
fi

printf '\n[mnemo] Use memory search and context for recall. For saving, the per-call hook must supply the execution identity. Do not create another memory store or invent a session identity.\n'

exit 0
