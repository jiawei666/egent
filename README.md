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

## Mobile pairing

On macOS, Linux with user systemd, or Windows with Task Scheduler, configure the dedicated Cloudflare tunnel in the [gateway guide](entry/bridge/README.md), then run `egent mobile enable` to start mobile access now and at login. Run `egent mobile pair` and scan the QR code in the app. Use `egent mobile status` to check connectivity and list devices, `egent mobile revoke <device-id>` to revoke access, or `egent mobile disable` to turn off managed access. The first device to redeem the code gains access to sessions and tools. Keep the code private.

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
  <img alt="Terminal and headless clients share one kernel per data directory" src="docs/assets/architecture.svg">
</picture>

`main.go` dispatches `egent serve` to `kernel/`, `egent -p` to `entry/cli` and interactive sessions to `entry/tui`. Both clients use `entry/client/` to find the shared kernel or launch `egent serve`.

- `kernel` assembles the service. `server/` implements the Connect services defined in `proto/egent/v2`.
- `application/` coordinates execution, middleware and persistence. The kernel has [two core subdomains](docs/adr/0007-agent-conversation.md). `domain/agent/` manages sessions, turns, collaboration, model requests and tools. It uses `domain/conversation/` for history, token budgets and compaction. `infrastructure/` provides SQLite, model providers, tools, MCP and tracing.
- `prompts/` holds the system instruction and runtime context the kernel renders; `config/` and `pkg/` are shared by the clients and the kernel.

## Reuse it, learn from it

- **Reuse** the shared kernel from a new client by following `entry/cli/run.go`.
- See [`docs/architecture.md`](docs/architecture.md) for package boundaries and interface ownership.
- **Performance**: the numbers behind the claim are under [Size and memory](#size-and-memory).

## Development

```sh
CGO_ENABLED=0 go build ./...
go vet ./...
gofmt -l .
```

## Docs

- [`docs/architecture.md`](docs/architecture.md): how the kernel is put together today.
- [`GLOSSARY.md`](GLOSSARY.md): the ubiquitous language shared by code, docs and tests.
- [`AGENTS.md`](AGENTS.md): package responsibilities and delivery rules.

## License

MIT, see [`LICENSE`](LICENSE).
