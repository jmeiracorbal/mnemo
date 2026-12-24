# Mnemo

Persistent, local-first memory for coding agents and other applications. Mnemo owns project identity, observations and memory semantics independently of any agent or harness. Claude Code, Codex, Cursor, OpenCode and Pi can share project memory without sharing their native session formats.


```mermaid
flowchart LR
    A["Coding agents"] --> M["Mnemo"]
    B["Go applications and CLI"] --> M
    M --> S[("Local memory")]
    S --> M
```


Install once, activate the projects that should use memory, then save and retrieve decisions across sessions. Start with [Quick start](Quick-Start); use [Architecture](Architecture) to understand the internal boundaries.

## Documentation

### Getting started

- [Installation](Installation)
- [Quick start](Quick-Start)
- [CLI reference](CLI-Reference)
- [Troubleshooting](Troubleshooting)

### Architecture

- [Architecture overview](Architecture)
- [Component boundaries](Component-Boundaries)
- [Event-driven controller](Durable-Events)
- [Public protocol](Public-Protocol)
- [Persistence and transactions](Storage-and-Migrations)
- [Project isolation](Project-Isolation)
- [Recovery and lifecycle](Recovery-and-Lifecycle)

### Integration

- [Agent integrations](Agent-Integrations)
- [MCP integration](MCP-Integration)
- [Native agent integrations](Native-Agent-Integrations)
- [Go client](Go-Client)
- [Observation extensions](Observation-Extensions)

### Development

- [Architectural invariants](Architectural-Invariants)
- [Testing strategy](Testing-Strategy)
- [Contributing](Contributing)

The wiki describes current repository behavior. For the features in a particular installed version, see the [release notes](https://github.com/jmeiracorbal/mnemo/releases).
