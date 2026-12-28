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

## 手机配对

macOS、支持用户级 systemd 的 Linux 和启用任务计划程序的 Windows 均可托管手机访问。先按[网关说明](entry/bridge/README.md)配置专用 Cloudflare 隧道，再用 `egent mobile enable` 开启手机访问并随登录启动。执行 `egent mobile pair` 后在手机 App 中扫码。用 `egent mobile status` 检查连接和设备，`egent mobile revoke <设备ID>` 撤销配对，`egent mobile disable` 关闭托管的手机访问。首台使用有效二维码的设备可以读取会话和调用工具，请勿分享二维码。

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
  <img alt="终端界面和无头客户端共用内核，每个数据目录一个实例" src="docs/assets/architecture.zh-CN.svg">
</picture>

`main.go` 分派入口：`egent serve` 交给 `kernel/`，`egent -p` 交给 `entry/cli`，交互界面交给 `entry/tui`。两者共用 `entry/client/`，自动发现或启动 `egent serve`。

- `kernel` 装配模型、工具、MCP、日志和存储，`server/` 实现 `proto/egent/v2` 定义的 Connect 服务。
- `application/` 协调执行、中间件与持久化。内核有[两个核心子域](docs/adr/0007-agent-conversation.md)。`domain/agent/` 负责会话、轮次、协作、模型请求与工具，使用 `domain/conversation/` 提供的历史、预算与压缩能力。`infrastructure/` 提供 SQLite、模型、工具与观测等实现。
- `prompts/` 放内核渲染的系统指令与运行时上下文；`config/`、`pkg/` 由客户端与内核共用。

## 当框架用、当范本读

- **复用**：参照 `entry/cli/run.go` 编写新客户端，接入共享内核。
- 分层和接口归属见 [`docs/architecture.md`](docs/architecture.md)。
- **性能**：实测数据见上文[体积与内存](#体积与内存)。

## 开发与验证

```sh
CGO_ENABLED=0 go build ./...
go vet ./...
gofmt -l .
```

## 文档

- [`docs/architecture.md`](docs/architecture.md)：内核当前的整体结构。
- [`GLOSSARY.md`](GLOSSARY.md)：代码、文档和测试共用的通用语言。
- [`AGENTS.md`](AGENTS.md)：目录职责与交付约定。

## License

MIT，见 [`LICENSE`](LICENSE)。
