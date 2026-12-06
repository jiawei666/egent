<p align="center">
  <img src="docs/assets/logo.svg" alt="egent" width="480">
</p>

[English](README.md) · [简体中文](README.zh-CN.md)

**A lightweight Coding Agent written in Go.**

ReAct loop at the core. Small binary, small memory footprint.

Depends only on domain interfaces, so it doubles as a framework.

[![ci](https://github.com/jiawei666/egent/actions/workflows/ci.yml/badge.svg)](https://github.com/jiawei666/egent/actions/workflows/ci.yml)
[![npm](https://img.shields.io/npm/v/@jiawei666/egent)](https://www.npmjs.com/package/@jiawei666/egent)
[![go](https://img.shields.io/github/go-mod/go-version/jiawei666/egent)](go.mod)
[![license](https://img.shields.io/badge/license-MIT-6B50FF)](LICENSE)

## Size and memory

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/size-memory.dark.svg">
  <img alt="Idle memory and install size versus Codex CLI and Claude Code" src="docs/assets/size-memory.svg">
</picture>

Release binary 62 MB, 63 MB peak during a real turn, 140 ms warm start; 7 in parallel about 300 MB in total.

## Features

| Capability | Detail |
| --- | --- |
| ReAct loop | turn → step → model call + tool execution; built-in `read`, `grep`, `bash`, `edit`, `write` |
| Skills | `.agents/skills`, body loaded on demand |
| MCP | stdio and streamable HTTP |
| Multi-agent | `subagent`, `send_message`, `close_subagent` |
| Sessions | append-only SQLite log + automatic compaction |
| Models | OpenAI Responses, Anthropic Messages |
| Entry points | TUI, or `egent -p "..."` headless |
| Tracing | OTLP → Langfuse |

## Quick start

```sh
npm install -g @jiawei666/egent
egent
```

The first run creates `~/.egent/config.json`; fill in `llm.api_key` and start again.

From source:

```sh
git clone https://github.com/jiawei666/egent.git && cd egent
cp .env.example .env   # set EGENT_LLM_PROVIDER and EGENT_LLM_API_KEY
go run .
```

Requires Go 1.24+, a model endpoint and `bash`.

## Configuration

Common variables:

| Variable | Purpose |
| --- | --- |
| `EGENT_LLM_PROVIDER` | `openai` or `anthropic` |
| `EGENT_LLM_API_KEY` | credential for the selected provider |
| `EGENT_LLM_MODEL` | empty picks from the available model list; switch at runtime with `/model` |
| `EGENT_WORKDIR` | default working directory for tools |
| `EGENT_SQLITE_PATH` / `EGENT_LOG_PATH` | session database and log, under `~/.egent/` by default |

Full list in [`.env.example`](.env.example). MCP servers go in `~/.egent/mcp.json`:

```json
{
  "servers": {
    "filesystem": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "."]}
  }
}
```

## Architecture

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture.dark.svg">
  <img alt="Layered architecture" src="docs/assets/architecture.svg">
</picture>

Per-package responsibilities: [`AGENTS.md`](AGENTS.md).

## Reuse it, learn from it

- **Reuse**: take `app/` and `main.go`, swap the entry layer, and you have your own agent.
- **Conventions**: layering, comments, migrations and error sentinels are ordinary `guardrail/` tests.
- **Performance**: measurements live in [`docs/benchmark.md`](docs/benchmark.md).
- **Regressions**: `eval/run.sh` runs a small task set.

## Development

```sh
CGO_ENABLED=0 go test ./...
go vet ./...
go test ./guardrail
```

## Docs

- [`docs/guide.md`](docs/guide.md): full guide in Chinese — keys, commands, MCP, context strategy, current limits.
- [`docs/benchmark.md`](docs/benchmark.md): startup and memory benchmarks.
- [`docs/resource-usage.md`](docs/resource-usage.md): multi-process and long-session measurements.
- [`docs/observability.md`](docs/observability.md): Langfuse setup.
- [`eval/README.md`](eval/README.md): regression task set.
- [`AGENTS.md`](AGENTS.md): package responsibilities and delivery rules.

## License

MIT, see [`LICENSE`](LICENSE).
