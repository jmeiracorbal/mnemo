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

INPUT=$(cat)
WORKSPACE=$(echo "$INPUT" | mnemo json workspace_roots 0 2>/dev/null)
PROMPT=$(echo "$INPUT" | mnemo json prompt 2>/dev/null)

# Only an explicitly supplied, existing absolute workspace is authoritative.
case "$WORKSPACE" in
  /*) ;;
  *) exit 0 ;;
esac
[ -d "$WORKSPACE" ] || exit 0

PROJECT_ROOT=$(git -C "$WORKSPACE" rev-parse --show-toplevel 2>/dev/null || echo "$WORKSPACE")
MNEMO_FILE="${PROJECT_ROOT}/.mnemo"
[ -f "$MNEMO_FILE" ] && PROJECT=$(mnemo json id < "$MNEMO_FILE" 2>/dev/null)
[ -z "$PROJECT" ] && exit 0

# Inject project context without publishing a guessed session identity.
printf "\n[mnemo] Project context (%s). Session-associated MCP writes require the native identity from the per-call hook.\n" "$PROJECT"

CONTEXT=$(mnemo context "$PROJECT" 2>/dev/null)
if [ -n "$CONTEXT" ]; then
  printf "\n%s\n" "$CONTEXT"
fi

# Prompt-specific search: only if prompt has meaningful content (>20 chars)
PROMPT_LEN=${#PROMPT}
if [ "$PROMPT_LEN" -gt 20 ]; then
  SEARCH_QUERY=$(echo "$PROMPT" | cut -c1-100)
  SEARCH_RESULTS=$(mnemo search "$SEARCH_QUERY" --project "$PROJECT" --limit 3 2>/dev/null)
  if [ -n "$SEARCH_RESULTS" ] && ! echo "$SEARCH_RESULTS" | grep -q "^No memories found"; then
    printf "\n[mnemo] Relevant memories for this prompt:\n%s\n" "$SEARCH_RESULTS"
  fi
fi

printf '\n[mnemo] Use memory search and context for recall. For saving, the per-call hook must supply the execution identity. Do not create another memory store or invent a session identity.\n'

exit 0
