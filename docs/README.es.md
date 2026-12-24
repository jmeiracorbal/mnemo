<p align="center">
  <a href="https://jmeiracorbal.github.io/mnemo/">
    <img src="../assets/brand/mnemo-banner.png" alt="mnemo — persistent memory for AI coding agents" width="340">
  </a>
</p>

<p align="center">Memoria persistente para agentes de programación con IA.</p>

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

Mnemo guarda el conocimiento del proyecto localmente en SQLite y lo recupera entre sesiones mediante un contrato independiente de los agentes.

- **Guardar:** decisiones, aprendizajes y observaciones estructuradas.
- **Recuperar:** buscar y consultar la memoria del proyecto en sesiones posteriores.
- **Controlar:** activar solo los proyectos elegidos y diagnosticar las integraciones con `mnemo doctor`.

Claude Code, Codex, Cursor, OpenCode y Pi. macOS y Linux (amd64/arm64).

## Inicio rápido

```bash
curl -sSf https://raw.githubusercontent.com/jmeiracorbal/mnemo/main/install.sh | bash
cd your-project
mnemo init --agent=all
mnemo doctor --agent=all --path=.
```

Después de guardar una decisión con `mem_save`, búscala desde el directorio del proyecto (salida de ejemplo abreviada):

```console
$ mnemo search "SQLite" --project="$(mnemo json id < .mnemo)" --limit=1
Found 1 memories:

[1] (decision) — Use SQLite for local persistence
    Keep project memory on the local machine.
    ...
```

## Documentación

**[Consulta la wiki (en inglés)](https://github.com/jmeiracorbal/mnemo/wiki)**

[Instalación](https://github.com/jmeiracorbal/mnemo/wiki/Installation) | [Integración de agentes](https://github.com/jmeiracorbal/mnemo/wiki/Agent-Integrations) | [Referencia CLI](https://github.com/jmeiracorbal/mnemo/wiki/CLI-Reference) | [Arquitectura](https://github.com/jmeiracorbal/mnemo/wiki/Architecture)

[Contribuir](../CONTRIBUTING.md) | [Hoja de ruta](../ROADMAP.md) | [Seguridad](../SECURITY.md) | [Apache 2.0](../LICENSE) · [NOTICE](../NOTICE)
