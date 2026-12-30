# Agent integrations and hooks

Read this guide before changing a hook, setup flow or supported agent
integration.

## Canonical MCP write contract

Every memory-writing MCP call must explicitly receive:

- `project`: the unique identifier in `.mnemo`.
- `directory`: the workspace of that session, not project identity.

The controller creates and owns the session bound to the adapter's native
execution ID. Callers must not provide, recover or generate mnemo session IDs.
A verified per-call MCP carrier, a documented inherited process environment or
a signed hook credential supplies the native ID. The common ToolCallAdapter
receives the invocation's name, metadata and arguments; the adapter selects its
verified carrier. Ordinary tool arguments are not trusted as identity. Native
extensions supply the ID from their invocation context.
There is no filesystem or hook-order correlation. The runtime rejects missing
or malformed carriers rather than substituting a PID, path or recent session.
If an integration lacks a verified carrier, do not register session-associated
MCP tools. Other tools remain available.

The controller derives the canonical execution key from agent + project +
native ID. A single durable `session.write` command carries native identity,
the transport instance and PID for MCP, and exactly one typed memory mutation.
The controller reserves the request identity first, then resolves the binding
and transport ownership and writes memory within the command savepoint.
A rejected write leaves no session or binding changes. The independent
`session.resolve` operation remains available for explicit lifecycle consumers,
not as a preliminary agent memory write. An MCP instance can
own multiple independent native sessions; it is not their execution identity.
Existing open native sessions can acquire transport ownership, but another
active connection cannot steal them. Closing a connection closes its owned
sessions; a new connection can establish a successor to its predecessor's
closed transport session without reopening historical sessions. Native-only
sessions retain their native lifecycle. Explicit transport-only clients
remain supported; this is never a fallback for a configured agent.

OpenCode supplies `params._meta["ai.opencode/sessionID"]` (verified in
[OpenCode v2.6.7](https://github.com/anomalyco/opencode/blob/v2.6.7/packages/core/src/mcp/client.ts)).
Cursor supplies its conversation identity only in hook payloads, never to MCP
servers. Its adapter implements `CredentialAdapter`: a `preToolUse` hook runs
`mnemo credential --agent=cursor`, which asks the adapter to read the payload,
signs the native ID together with the agent, project, tool, arguments and a
nonce (`internal/requestauth`), and returns the original arguments plus the
reserved `_mnemo_credential` argument through the hook's `updated_input`. The
MCP runtime verifies the credential before `session.write`; a missing,
altered, replayed or expired credential is rejected. See
[Cursor session credential](../events/cursor/session-carrier.md).

Hooks may rewrite tool arguments only to attach such a credential. This is the
one sanctioned exception to "hooks do not change the call": the signature, not
the hook's position in the call path, is what makes the identity trustworthy.

## Native extension transports

MCP is not mandatory when an agent provides a stronger native extension API.
Pi is the current example: `scripts/pi/extensions/mnemo.ts` obtains
`ctx.sessionManager.getSessionId()` for every lifecycle event and custom-tool
call. Its tools invoke the controller with `agent=pi` and that native ID; the
extension never receives or submits a mnemo session ID. Do not restore Pi's
static MCP configuration: it cannot inject a Pi session ID into its child
process. Register tools synchronously while loading the extension, not from an
asynchronous session event.

## Adapter boundaries

`internal/adapters/mcp` owns the existing MCP server, tool registration, runtime
and transport-specific presentation. `internal/adapters/native` owns native
agent tool dispatch and validates its explicit workspace metadata;
`cmd/mnemo` parses CLI flags and configures the public client. Both use `internal/adapters/toolargs` for shared argument decoding and
`internal/adapters/agents` for agent-specific identity contracts. No agent
implements an identical argument parser merely to satisfy an interface. The
controller and persistence do not depend on these presentation adapters.

## Integration ownership

The `mnemo` binary is the only owner of every agent integration. `mnemo setup
refresh` installs global instructions, the MCP server registration, hooks and
skills; `install.sh` and `mnemo update` run it, and `mnemo doctor --fix` runs it
to repair an agent. Do not ship agent plugins or marketplace entries: earlier
releases did, Claude Code and Codex then started two mnemo MCP servers, and the
plugin and setup drifted apart.

Hook scripts are embedded assets under `scripts/<agent>/hooks/`. Setup installs
them with explicit file modes and registers them with absolute paths in the
agent's own configuration:

- Claude Code: scripts in `<config dir>/hooks/mnemo/`, registered in
  `<config dir>/settings.json` in exec form (`command` plus `args`), where
  `<config dir>` is `CLAUDE_CONFIG_DIR` or `~/.claude`. Every hook whose command
  lives in that directory belongs to mnemo; setup replaces those entries and
  leaves the user's other hooks and settings untouched.
- Codex and Cursor: scripts and `hooks.json` under `~/.codex` and `~/.cursor`.

Before changing hooks, verify names and paths across the embedded scripts, the
registration in the agent spec, the `doctor` runtime check and tests.

Earlier releases installed a `mnemo@mnemo` plugin for Claude Code and Codex.
`mnemo doctor` reports it as `legacy_plugin.<agent>` and `mnemo doctor --fix`
removes it through the agent's own CLI (`claude plugin uninstall`, `codex
plugin remove`); setup never edits an agent's plugin registry directly.

Hooks and extensions may inject context and publish durable events, but must
not write SQLite or invoke retired `mnemo save`, `mnemo capture`, or `mnemo
session start/compact/end` commands. Events go to the installation-wide
controller. A hook may publish only when its adapter supplies its own native
execution ID.
The Go controller derives the canonical execution key; hooks and extensions do
not calculate it. Do not substitute a path, PID, another agent's native ID or
a latest-session lookup when it is unavailable; report the adapter capability
instead. See [`docs/DURABLE_EVENTS.md`](../DURABLE_EVENTS.md).

The `internal/projectmarker` package is the single authority for reading and
validating `.mnemo.id`. Go consumers use it directly; shell and TypeScript
integrations use `mnemo projects id <absolute-directory>`. The command returns
the ID on stdout, exits 3 only when the marker is absent, and reports malformed
markers and invalid workspaces as errors. No controller or SQLite access is
needed for this local metadata read. Git worktrees resolve their root; non-Git
workspaces use only the explicit directory. A Git discovery failure must not
select another marker, and a missing hook workspace must not select the
process working directory. Legacy identity derivation is exclusive to explicit
migration, never runtime resolution.

The `internal/adapters/toolargs` package decodes tool inputs for MCP and
native agents before controller dispatch. Integer fields reject fractional,
non-numeric, and out-of-range values; booleans and strings reject other JSON
types. Omitted fields use the documented tool defaults. Native adapters
retain validated workspace scope; an invalid project filter must never widen
a query. Session-associated tools decode required content and other inputs
before resolving a session. The public domain contract and controller remain
unchanged.

## Integration failure handling

An absent project marker (exit status 3 from `mnemo projects id`) means the
workspace is intentionally inactive. Invalid markers, malformed hook input,
missing required session carriers, unavailable context and failed publication
are failures, not empty memory or successful activation.

The shell context hooks announce retrieval only after the actual controller
query succeeds. Claude Code reports hook failures through stderr and a
non-blocking error status; Codex uses a structured `systemMessage` warning
with `continue: true`, and returns actual context as plain SessionStart
stdout on success. Cursor reports context/search failures as hook diagnostics.
Do not inject raw stderr or partial command output into agent context: report
the operation and direct the operator to `mnemo doctor`.

Pi validates its required event map before registering tools or lifecycle
handlers and reports runtime publication failures through its notification
surface. OpenCode checks command exit status before accepting context or
announcing successful initialization. A failed compaction never re-injects
stale cached context. The next context hook performs a fresh read without
re-publishing a successfully submitted session-start event. An event
publication error means delivery is not
confirmed, not that an accepted event has been rolled back.

No integration may create another memory store, infer a native identity,
retry via a different transport, or claim a successful delivery on failure.
Agent runtime behavior must remain non-blocking where the platform allows it;
the controller retains durable delivery and execution ownership.

Doctor checks the exact runtime assets and managed skill files against the
embedded assets of the running binary, using the same inventory as setup.
It also checks the agent-specific skill discovery links. Stale or missing
files are repaired through the existing `mnemo doctor --fix` / setup refresh
path. The memory skill uses the canonical project resolver and delegates
integration failures to the doctor skill; neither retries uncertain writes.
Doctor and `mem_doctor` read the same `delivery.failures.check` snapshot through
the public client. They report pending dependencies, transient failures and
permanent rejection history without payloads or raw errors. Repair is limited
to the existing authorized setup/controller and execution binding paths; the
original delivery is retried by the transport and resolved by Mnemo.

## Skills

Setup installs every embedded skill (`mnemo-memory` and `mnemo-doctor`) under
`~/.agents/skills/<name>/`. If an agent reads that path directly, do not create
a redundant copy or symlink. Otherwise, declare the agent's skills directory
through `AgentSkillSpec.SkillsDir` in the agent spec; setup links each skill
into it. Do not add hard-coded global skill paths. Validate the resulting
layout in an isolated `HOME`.

## Required validation

- Test shipped hook configuration against real script paths and filenames.
- Test that hooks contain no direct session-associated writes.
- Test metadata consistency and the affected hook/setup flow end to end.
- Test `mnemo doctor` and `mnemo doctor --fix` for the affected agent.
- Update user documentation whenever installation, hook or MCP behavior changes.

Cursor project rules are embedded from `templates/rules/cursor.mdc` only. OpenCode's plugin is the authoritative source of its hook-to-event translation; only integrations consuming the event registry register a map. MCP provenance reports the configured metadata rather than deriving client identity from the agent identity.

Agent adapters extract native identities from their verified carriers and pass explicit agent, project and native IDs to the canonical execution-identity constructor in internal/domain. They do not implement or override execution-key derivation. The registry controls adapter availability, not domain identity. A valid explicit agent identifier need not be registered in the receiving controller. Native and MCP integration entry points still require the appropriate registered adapter and verified carrier. NUL separators in identities are rejected to prevent ambiguous key encodings.

Codex and Cursor do not need a no-op Stop hook. Setup refresh and uninstall
remove the previously managed stop command and script only when the file is
missing or matches the retired asset's SHA-256. Custom files and symlinks are
preserved. Active hooks are reconciled by managed command, not concatenated.
Codex trust is positional: changed positions must be reviewed again, never
automatically assigned to another command. Submitting a session summary only
persists memory; it does not close the controller-owned session.
