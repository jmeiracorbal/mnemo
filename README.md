<p align="center">
  <a href="https://jmeiracorbal.github.io/mnemo/">
    <img src="assets/brand/mnemo-banner.png" alt="mnemo — persistent memory for AI coding agents" width="920">
  </a>
</p>

<p align="center">
  <strong>Same source of truth across Claude Code, Codex, Cursor, OpenCode and Pi.</strong>
</p>

<p align="center">
  <a href="README.md">English</a> ·
  <a href="docs/README.es.md">Español</a> ·
  <a href="docs/README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache%202.0-0f1f38?labelColor=e2eaf2&color=0f1f38"></a>
  <a href="https://github.com/jmeiracorbal/mnemo/releases"><img alt="Release" src="https://img.shields.io/github/v/release/jmeiracorbal/mnemo?label=release&labelColor=e2eaf2&color=0f1f38"></a>
  <a href="https://github.com/jmeiracorbal/mnemo/stargazers"><img alt="Stars" src="https://img.shields.io/github/stars/jmeiracorbal/mnemo?style=flat&labelColor=e2eaf2&color=0f1f38"></a>
  <a href="https://go.dev"><img alt="Go" src="https://img.shields.io/badge/go-1.26-0f1f38?labelColor=e2eaf2&color=0f1f38"></a>
  <a href="https://sqlite.org"><img alt="Storage" src="https://img.shields.io/badge/storage-SQLite%2BFTS5-0f1f38?labelColor=e2eaf2&color=0f1f38"></a>
  <a href="https://github.com/jmeiracorbal/mnemo"><img alt="Platform" src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux-0f1f38?labelColor=e2eaf2&color=0f1f38"></a>
</p>

<p align="center">
  <img alt="Claude Code" src="https://img.shields.io/badge/Claude%20Code-supported-0f1f38?labelColor=e2eaf2&color=0f1f38">
  <img alt="Codex" src="https://img.shields.io/badge/Codex-supported-0f1f38?labelColor=e2eaf2&color=0f1f38">
  <img alt="Cursor" src="https://img.shields.io/badge/Cursor-supported-0f1f38?labelColor=e2eaf2&color=0f1f38">
  <img alt="OpenCode" src="https://img.shields.io/badge/OpenCode-supported-0f1f38?labelColor=e2eaf2&color=0f1f38">
  <img alt="Pi" src="https://img.shields.io/badge/Pi-supported-0f1f38?labelColor=e2eaf2&color=0f1f38">
</p>

<p align="center">
  <a href="#quick-start">Quick Start</a> ·
  <a href="#why-mnemo">Why mnemo?</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#supported-agents">Agents</a> ·
  <a href="#documentation">Docs</a> ·
  <a href="#community">Community</a> ·
  <a href="ROADMAP.md">Roadmap</a>
</p>

<p align="center">
  <img src="assets/brand/mnemo-terminal.png" alt="mnemo terminal demo" width="920">
</p>

---

## Why mnemo?

Agents forget. Markdown memory drifts. Hooks race. Setup fails silently.

| Without mnemo | With mnemo |
|---|---|
| Decisions vanish between sessions | Durable project memory in local SQLite |
| `MEMORY.md`, editor memory and chat notes diverge | One project-scoped source of truth for every supported agent |
| Global hooks run everywhere, or nowhere useful | Opt-in via `.mnemo`; unmarked projects are ignored |
| Silent misconfiguration | `mnemo doctor` explains exactly what is wired; `mnemo doctor --fix` repairs it |

Mnemo ships a stable memory contract that any harness can implement and validate.

## Quick Start

```bash
# 1. Install the latest stable release
curl -sSf https://raw.githubusercontent.com/jmeiracorbal/mnemo/main/install.sh | bash

# 2. Activate in a project
cd your-project
mnemo init --agent=all

# 3. Verify
mnemo doctor --agent=all --path=.
```

Then in your agent: `mem_save` a decision, close the session, open another — `mem_search` / `mem_context` finds it.

```bash
mnemo search "SQLite" --project "$(mnemo json id < .mnemo)"
```

The installer and `mnemo update` follow the latest published stable release (`v2.1.1`). Use `mnemo update --prerelease` only to opt into prereleases. See the [Installation](https://github.com/jmeiracorbal/mnemo/wiki/Installation) guide for updates and agent-specific setup.

## How it works

<p align="center">
  <img src="assets/brand/mnemo-flow.png" alt="agents → mnemo → local SQLite memory" width="920">
</p>

1. **Agents** talk to mnemo through MCP tools, hooks and portable Agent Skills.
2. **A local event controller** is the sole normal SQLite writer — publishers never open the database.
3. **Memories** stay on your machine: structured observations, tags, topic keys and session summaries in SQLite + FTS5.

```text
project/
├── .mnemo      # public project ID + activated agents (ignored by default)
├── AGENTS.md   # shared memory authority
├── CLAUDE.md   # Claude rules when selected
├── .cursor/    # Cursor rules when selected
└── .pi/        # Pi prompt extensions when selected
```

**Project marker:** `.mnemo` contains a public project UUID, not a credential. By default, `mnemo init` adds `/.mnemo` to `.gitignore` and refuses an already tracked marker. Use `mnemo init --track` to opt into tracking it when collaborators need local cloud sync. Cloud access requires a signed-in user with project membership as owner or a granted member; knowing the UUID grants no access. Cloud-only review does not require tracking `.mnemo`.

See [Durable Events](https://github.com/jmeiracorbal/mnemo/wiki/Durable-Events) for delivery and failure semantics.

## Highlights

- **Project-scoped activation** — global hooks stay inert without a valid `.mnemo`
- **MCP + native tools** — `mem_save`, `mem_search`, `mem_context`, `mem_doctor`, and more
- **Durable event controller** — JetStream per user; idempotent SQLite transactions
- **Controller-owned sessions** — agent-native execution IDs bind to one canonical session
- **Portable skills** — teach agents to use mnemo instead of falling back to native memory
- **Passive capture** — extract learnings from agent-provided output
- **Provenance** — SQL-queryable agent, tool, model and MCP client metadata
- **Diagnostics & repair** — `mnemo doctor` / `mnemo doctor --fix`, project merge/rename, `mnemo memories review`
- **Safe migrations & self-update** — schema upgrades on open; `mnemo update` for releases

## Supported Agents

| Agent | MCP | Hooks / runtime | Global instructions | Skill | Status |
|---|---:|---:|---:|---:|---|
| Claude Code | Yes | Session hooks | Yes | Yes | Supported |
| Codex | Yes | Session hooks | Yes | Yes | Supported |
| Cursor | Yes | Prompt hook | Yes | Yes | Supported |
| OpenCode | Yes | Plugin events | Yes | Yes | Supported |
| Pi | Native tools | Native extension | Yes | Yes | Supported |

Codex requires an interactive hook trust review after install — details in [Agent Integrations](https://github.com/jmeiracorbal/mnemo/wiki/Agent-Integrations).

Claude Code uses `CLAUDE_CONFIG_DIR` for its config directory when set, and defaults to `~/.claude`. Its MCP configuration `.claude.json` lives in that directory when `CLAUDE_CONFIG_DIR` is set, and in `$HOME` otherwise.

## Internal components

The agent adapters and durable event controller are maintained inside Mnemo (`internal/adapters` and `internal/events`). The CLI and MCP server use these packages directly.

## Installation options

| Path | Command |
|---|---|
| Pinned stable (`v2.1.1`) | <code>curl -sSf https://raw.githubusercontent.com/jmeiracorbal/mnemo/main/install.sh &#124; MNEMO_VERSION=v2.1.1 bash</code> |
| Latest stable | <code>curl -sSf https://raw.githubusercontent.com/jmeiracorbal/mnemo/main/install.sh &#124; bash</code> |
| One agent | `bash -s -- --agent=codex` |
| All agents | `bash -s -- --agent=all` |
| From source | `go build -o ~/.local/bin/mnemo ./cmd/mnemo/` |

The installer configures every agent: instructions, MCP server, hooks and skills. mnemo ships no agent plugins. If you installed the mnemo Claude Code or Codex plugin from an earlier release, `mnemo doctor` reports it and `mnemo doctor --fix` removes it and restores the installer setup.

Full update flags and uninstall steps: [Installation](https://github.com/jmeiracorbal/mnemo/wiki/Installation).

## Documentation

| Guide | Contents |
|---|---|
| [Wiki home](https://github.com/jmeiracorbal/mnemo/wiki) | User documentation and navigation |
| [Installation](https://github.com/jmeiracorbal/mnemo/wiki/Installation) | Binary, controller, activation, updates |
| [Agent integrations](https://github.com/jmeiracorbal/mnemo/wiki/Agent-Integrations) | Native IDs, hooks, tools, Codex trust |
| [Durable events](https://github.com/jmeiracorbal/mnemo/wiki/Durable-Events) | Controller architecture and failure behavior |
| [CLI reference](https://github.com/jmeiracorbal/mnemo/wiki/CLI-Reference) | Commands, MCP tools, search modes |
| [Troubleshooting](https://github.com/jmeiracorbal/mnemo/wiki/Troubleshooting) | Diagnostics and controller recovery |
| [Storage](https://github.com/jmeiracorbal/mnemo/wiki/Storage-and-Migrations) | SQLite, migrations, sqlc |
| [Roadmap](ROADMAP.md) | Planned product and maintenance work |

## Design principles

- **Local-first** — memory stays on your machine in SQLite
- **Agent-neutral** — one memory authority across supported coding agents
- **Opt-in by project** — global integrations are inert without `.mnemo`
- **Diagnosable** — every setup surface can be checked without mutation, and `mnemo doctor --fix` repairs it
- **Repairable** — duplicate projects and memory conflicts are visible and fixable via CLI

## Community

Star the repo if mnemo helps your agent workflow — it signals that local, agent-neutral memory is worth building.

- [Contributing](CONTRIBUTING.md) — build, test, and open a PR
- [Code of Conduct](CODE_OF_CONDUCT.md) — community standards
- [Security](SECURITY.md) — private vulnerability reporting
- [Site](https://jmeiracorbal.github.io/mnemo/) · [Wiki](https://github.com/jmeiracorbal/mnemo/wiki) · [Roadmap](ROADMAP.md)

## License

[Apache 2.0](LICENSE): use, modify and distribute freely; retain the copyright notice and include [NOTICE](NOTICE) in all distributions.

## Extensible observation metadata

Mnemo supports installation-defined, typed and indexed observation extensions through the public `mnemo/1` protocol. Declare versioned schema chains in the installation's existing `~/.mnemo/config.toml` and let the managed controller perform a validated restart after a configuration change. Use `mnemo controller status` to inspect its state and `mnemo controller restart` for an explicit restart. Inspect the registered versions with `mnemo extensions list`. Extension fields remain separate from observation content. See [Observation extensions](docs/EXTENSIONS.md) for schema evolution, filtering, conditional writes and archive portability.
