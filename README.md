<p align="center">
  <a href="https://jmeiracorbal.github.io/mnemo/">
    <img src="assets/brand/mnemo-banner.png" alt="mnemo — persistent memory for AI coding agents" width="620">
  </a>
</p>

<p align="center">
  <a href="README.md">English</a> ·
  <a href="docs/README.es.md">Español</a> ·
  <a href="docs/README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="https://github.com/jmeiracorbal/mnemo/releases"><img alt="Release" src="https://img.shields.io/github/v/release/jmeiracorbal/mnemo?label=release&amp;labelColor=e2eaf2&amp;color=0f1f38"></a>
  <a href="LICENSE"><img alt="Apache 2.0" src="https://img.shields.io/badge/license-Apache%202.0-0f1f38?labelColor=e2eaf2&amp;color=0f1f38"></a>
  <a href="https://github.com/jmeiracorbal/mnemo/stargazers"><img alt="Stars" src="https://img.shields.io/github/stars/jmeiracorbal/mnemo?style=flat&amp;labelColor=e2eaf2&amp;color=0f1f38"></a>
</p>

Mnemo stores project knowledge locally in SQLite and makes it available across sessions through one agent-independent memory contract.

- **Remember:** save decisions, learnings and structured observations.
- **Recall:** search and retrieve project memory in later sessions.
- **Stay in control:** activate only selected projects; inspect integrations with `mnemo doctor`.

Claude Code, Codex, Cursor, OpenCode and Pi. macOS and Linux (amd64/arm64).

## Quick start

```bash
curl -sSf https://raw.githubusercontent.com/jmeiracorbal/mnemo/main/install.sh | bash
cd your-project
mnemo init --agent=all
mnemo doctor --agent=all --path=.
```

## How it works

**Session 1 — Claude Code**

> **You:** Use UUIDs for public identifiers, never database row IDs.
>
> **Agent:** I'll follow that convention.

*Mnemo stores the project decision in the background.*

**Session 2 — Codex, same project**

> **You:** Add an endpoint to retrieve a customer.
>
> **Agent:** I'll use the customer's UUID in the endpoint, following our previous decision.

*Mnemo supplies the relevant memory. No manual save or search command is needed.*

Illustrative interaction with an enabled Mnemo integration.

## Documentation

**[Read the wiki](https://github.com/jmeiracorbal/mnemo/wiki)**

[Installation](https://github.com/jmeiracorbal/mnemo/wiki/Installation) | [Agent integrations](https://github.com/jmeiracorbal/mnemo/wiki/Agent-Integrations) | [CLI reference](https://github.com/jmeiracorbal/mnemo/wiki/CLI-Reference) | [Architecture](https://github.com/jmeiracorbal/mnemo/wiki/Architecture)

[Contributing](CONTRIBUTING.md) | [Roadmap](ROADMAP.md) | [Security](SECURITY.md) | [Apache 2.0](LICENSE) · [NOTICE](NOTICE)
