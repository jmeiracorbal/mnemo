<p align="center">
  <a href="https://jmeiracorbal.github.io/mnemo/">
    <img src="../assets/brand/mnemo-banner.png" alt="mnemo — persistent memory for AI coding agents" width="620">
  </a>
</p>

<p align="center">
  <a href="../README.md">English</a> ·
  <a href="../docs/README.es.md">Español</a> ·
  <a href="../docs/README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="https://github.com/jmeiracorbal/mnemo/releases"><img alt="Release" src="https://img.shields.io/github/v/release/jmeiracorbal/mnemo?label=release&amp;labelColor=e2eaf2&amp;color=0f1f38"></a>
  <a href="../LICENSE"><img alt="Apache 2.0" src="https://img.shields.io/badge/license-Apache%202.0-0f1f38?labelColor=e2eaf2&amp;color=0f1f38"></a>
  <a href="https://github.com/jmeiracorbal/mnemo/stargazers"><img alt="Stars" src="https://img.shields.io/github/stars/jmeiracorbal/mnemo?style=flat&amp;labelColor=e2eaf2&amp;color=0f1f38"></a>
</p>

Mnemo 将项目知识保存在本地 SQLite 中，通过独立于代理的统一记忆协议跨会话使用。

- **记忆：** 保存决策、经验和结构化观察记录。
- **检索：** 在后续会话中搜索和读取项目记忆。
- **控制：** 仅在选定项目中启用，并使用 `mnemo doctor` 检查集成。

支持 Claude Code、Codex、Cursor、OpenCode 和 Pi。适用于 macOS 和 Linux（amd64/arm64）。

## 快速开始

```bash
curl -sSf https://raw.githubusercontent.com/jmeiracorbal/mnemo/main/install.sh | bash
cd your-project
mnemo init --agent=all
mnemo doctor --agent=all --path=.
```

## 工作原理

**会话 1 — Claude Code**

> **你：** 对外标识符使用 UUID，不使用数据库内部行 ID。
>
> **代理：** 我会遵循这一约定。

*Mnemo 在后台保存项目决策。*

**会话 2 — Codex，同一项目**

> **你：** 添加一个查询客户的 API 端点。
>
> **代理：** 根据之前的决策，我会在端点中使用客户的 UUID。

*Mnemo 提供相关记忆，无需手动执行保存或检索命令。*

以上为启用 Mnemo 集成后的示例交互。

## 文档

**[阅读 Wiki（英文）](https://github.com/jmeiracorbal/mnemo/wiki)**

[安装](https://github.com/jmeiracorbal/mnemo/wiki/Installation) | [代理集成](https://github.com/jmeiracorbal/mnemo/wiki/Agent-Integrations) | [CLI 参考](https://github.com/jmeiracorbal/mnemo/wiki/CLI-Reference) | [架构](https://github.com/jmeiracorbal/mnemo/wiki/Architecture)

[贡献](../CONTRIBUTING.md) | [路线图](../ROADMAP.md) | [安全](../SECURITY.md) | [Apache 2.0](../LICENSE) · [NOTICE](../NOTICE)
