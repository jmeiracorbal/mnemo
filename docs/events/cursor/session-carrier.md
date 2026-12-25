# Cursor session credential

## Why a credential

Cursor does not send a session or conversation identity to MCP servers. This
was measured with a probe MCP server on 2026-09-16 and again on 2026-12-25:
`initialize` and `tools/call` carried no identity, the MCP process environment
had no session variable, and `tools/call` metadata held only `progressToken`
(an integer unrelated to the hook's `tool_use_id`).

Cursor does expose `conversation_id` in hook payloads. Mnemo does not correlate
hooks and MCP calls through shared files or temporal ordering, because
overlapping conversations make that ambiguous. Instead the hook attaches the
identity to the call itself, and the MCP server accepts it only if it is signed.

## Flow

1. `mnemo setup refresh` (or `mnemo doctor --fix`) creates
   `~/.mnemo/request-auth.key` (mode 0600, random 32 bytes) if absent and
   installs a `preToolUse` hook with `failClosed: true`, matching only
   `MCP:mem_save`, `mem_save_prompt`, `mem_session_summary` and
   `mem_capture_passive`. An existing key is never rotated.
2. For each matching call the hook runs `mnemo credential --agent=cursor`. The
   Cursor adapter parses the payload; the command resolves the project from
   the `.mnemo` marker at the workspace root, signs the call and the adapter
   formats the response: `updated_input` with the original arguments and
   `_mnemo_credential`.
3. The MCP server (`MNEMO_AGENT=cursor`) loads the key at startup, verifies the
   credential against the exact agent, project, tool and arguments, then derives
   the identity with the adapter and sends `session.resolve`.

The credential binds agent, project, native ID, tool, a digest of the
arguments, a timestamp (30 s window) and a one-time nonce. A value supplied by
the model is overwritten by the hook, and a forged or reused one is rejected.

## What this does and does not protect

An adapter that implements `CredentialAdapter` makes the key mandatory for its
agent: the MCP server refuses to start without it, setup provisions it and
`doctor` checks it. Those components contain no agent-specific logic.

## Trust model

Mnemo is a local application that runs with the user's permissions. The
credential guarantees the integrity of MCP requests within that trust model:
an identity cannot be invented or altered by the model. It does not isolate
Mnemo from processes with the same privileges. `mnemo credential` signs
whatever hook payload it receives, so a process that can run it, or read the
key, can sign a fabricated identity. Separating privileges is out of scope.

## Replay

Each MCP process remembers the nonces it has accepted, so a credential is
single-use per process. Two processes could both accept one credential within
its 30 s window. Writes therefore take their idempotency key from the verified
nonce and the operation (`mem_save`, `mem_save_prompt`, `mem_session_summary`,
`mem_capture_passive`), never from the token text, so a replay reaches the
controller with the same key and creates no second memory. `session.resolve`
keeps a fresh key: resolving is idempotent and must not skip transport
ownership. A `request_id` supplied explicitly to `mem_save` is used as given.

Known limitation: resolving the session and writing are separate controller
commands. If the first process closed and a second one replays the credential,
the write is rejected (`request_id_reuse`) but the second process has already
resolved a successor session, which stays empty and open until that process
closes. Removing it needs resolution and write in one controller transaction,
a separate architectural decision. The controller integration test checks
that replay does not duplicate memory or move the original observation;
the successor's remaining open is not a required behavior.

It protects against a model that invents or copies an identity, a prompt
injection that does the same, and a hook that does not run (the call is then
rejected, not accepted unsigned).

## Measured behavior

- `cursor-agent` 2026.09.28 delivers the hook's `updated_input` to the MCP
  server and overwrites a model-supplied value; without the hook, a supplied
  value passes through, which is why an unsigned value is never accepted.
- The IDE's handling of `updated_input`, overlapping conversations and
  compaction has not been verified. Revalidate after upgrading Cursor.

## Operations

- Missing or unsafe key: the Cursor MCP server refuses to start and
  `mnemo doctor` reports it; `mnemo doctor --fix` recreates a missing key.
- Replacing the key invalidates only in-flight credentials.
- Uninstalling the Cursor integration leaves the key, as it is shared.
