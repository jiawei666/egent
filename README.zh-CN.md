<p align="center">
  <img src="docs/assets/logo.svg" alt="egent" width="480">
</p>

[English](README.md) · 简体中文

**用 Go 写的轻量级 coding agent。**

ReAct 循环内核，体积小、占用内存小。

只依赖领域接口，也可以当框架复用。

[![ci](https://github.com/jiawei666/egent/actions/workflows/ci.yml/badge.svg)](https://github.com/jiawei666/egent/actions/workflows/ci.yml)
[![npm](https://img.shields.io/npm/v/@jiawei666/egent)](https://www.npmjs.com/package/@jiawei666/egent)
[![go](https://img.shields.io/github/go-mod/go-version/jiawei666/egent)](go.mod)
[![license](https://img.shields.io/badge/license-MIT-6B50FF)](LICENSE)

## 体积与内存

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/size-memory.zh-CN.dark.svg">
  <img alt="体积与内存对比" src="docs/assets/size-memory.zh-CN.svg">
</picture>

发布包 62 MB，真实轮次峰值 63 MB，热启动到可输入 140 ms；7 路并行合计约 300 MB。

## 功能

| 能力 | 说明 |
| --- | --- |
| ReAct 循环 | 轮次 → 步骤 → 模型调用与工具执行；内置 `read`、`grep`、`bash`、`edit`、`write` |
| Skills | `.agents/skills`，正文按需加载 |
| MCP | stdio 与 streamable HTTP |
| 多 Agent 协同 | `subagent`、`send_message`、`close_subagent` |
| 会话持久化 | SQLite 追加日志 + 自动压缩 |
| 模型 | OpenAI Responses、Anthropic Messages |
| 入口 | TUI、`egent -p "..."` |
| 链路追踪 | OTLP → Langfuse |

## 快速开始

```sh
npm install -g @jiawei666/egent
egent
```

首次运行生成 `~/.egent/config.json`，填入 `llm.api_key` 后再启动。

从源码构建：

```sh
git clone https://github.com/jiawei666/egent.git && cd egent
cp .env.example .env   # 填 EGENT_LLM_PROVIDER 与 EGENT_LLM_API_KEY
go run .
```

需要 Go 1.24+、一个模型接口和 `bash`。

## 配置

常用变量：

| 变量 | 说明 |
| --- | --- |
| `EGENT_LLM_PROVIDER` | `openai` 或 `anthropic` |
| `EGENT_LLM_API_KEY` | 当前协议的凭据 |
| `EGENT_LLM_MODEL` | 留空则按可用模型列表自动选，运行中用 `/model` 切换 |
| `EGENT_WORKDIR` | 工具的默认工作目录 |
| `EGENT_SQLITE_PATH` / `EGENT_LOG_PATH` | 会话库与日志路径，默认在 `~/.egent/` |

完整列表见 [`.env.example`](.env.example)。MCP 服务器写在 `~/.egent/mcp.json`：

```json
{
  "servers": {
    "filesystem": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "."]}
  }
}
```

## 架构

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture.zh-CN.dark.svg">
  <img alt="分层架构" src="docs/assets/architecture.zh-CN.svg">
</picture>

各包职责见 [`AGENTS.md`](AGENTS.md)。

## 当框架用、当范本读

- **复用**：拆走 `app/` 与 `main.go`，换掉入口层就是自己的 Agent。
- **约定**：分层、注释、迁移、错误哨兵写成了 `guardrail/` 测试。
- **性能**：实测数据见 [`docs/benchmark.md`](docs/benchmark.md)。
- **回归**：`eval/run.sh` 跑一遍小回归集。

## 开发与验证

```sh
CGO_ENABLED=0 go test ./...
go vet ./...
go test ./guardrail
```

## 文档

- [`docs/guide.md`](docs/guide.md)：完整指南——按键、命令、MCP、上下文策略、当前边界。
- [`docs/benchmark.md`](docs/benchmark.md)：启动与内存对标。
- [`docs/resource-usage.md`](docs/resource-usage.md)：多进程与长会话实测。
- [`docs/observability.md`](docs/observability.md)：Langfuse 接入。
- [`eval/README.md`](eval/README.md)：回归集用法。
- [`AGENTS.md`](AGENTS.md)：目录职责与交付约定。

## License

MIT，见 [`LICENSE`](LICENSE)。
