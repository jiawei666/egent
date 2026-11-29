# egent

egent 是一个跑在终端里的 coding agent，同时也是一个以 coding agent 为目标的 Go Agent 框架。
它通过 ReAct 循环调用模型和文件、搜索、命令等工具，在 Bubble Tea 终端界面里完成真实的仓库修改。

## 特性

- **ReAct 执行循环**：轮次（Turn）→ 步骤（Step）→ 模型调用与工具执行，支持步骤内工具并行批次。
- **中间件**：轮次、步骤、模型、工具四类中间件按注册顺序由外向内包装，便于观测、限流和日志接入。
- **上下文管理**：token 预算估算、工具结果字节裁剪、历史投影与摘要压缩，超预算时自动生成压缩检查点。
- **多模型提供商**：OpenAI Responses API 与 Anthropic Messages API，流式与非流式响应归一化为同一套领域类型。
- **持久化会话**：SQLite（纯 Go 驱动，无 CGO）+ Goose 版本化 SQL 迁移，消息日志只追加。
- **事件流与子 Agent**：单消费者事件流、会话级订阅广播、输入注入（inbox）和子 Agent 编排。
- **终端界面**：流式输出、Markdown 渲染、工具结果折叠、文件 diff 预览、拖拽选择复制。
- **可观测性**：通过 OTLP/HTTP 把 agent、step、generation、tool 层级 trace 送到 Langfuse。

## 环境要求

- Go 1.24 及以上（版本以 `go.mod` 为准）
- 可用的模型接口与 API Key（OpenAI 或 Anthropic 兼容端点）
- `bash`（`bash` 工具依赖宿主机可用的 shell）

项目使用纯 Go SQLite 驱动，不需要 CGO，也不需要本地 C 编译器。

## 快速开始

```sh
git clone https://github.com/jiawei666/egent.git
cd egent
cp .env.example .env
```

编辑 `.env`，至少补齐以下三项：

```text
EGENT_LLM_PROVIDER=openai      # 或 anthropic
EGENT_LLM_MODEL=gpt-5-codex    # 换成实际使用的模型名
OPENAI_API_KEY=sk-...          # provider=anthropic 时改为 ANTHROPIC_API_KEY
```

然后启动：

```sh
go run .
```

默认会在当前目录创建 `./egent.db`（会话数据）和 `./log/egent.log`（运行日志），两者都不纳入版本控制。

## 配置

配置由 `config.Load` 统一读取：进程环境变量优先于 `.env` 文件。完整清单见 [`.env.example`](.env.example)。

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `EGENT_LLM_PROVIDER` | `openai` | `openai` 或 `anthropic` |
| `EGENT_LLM_MODEL` | 无（必填） | 模型名称 |
| `EGENT_LLM_CONTEXT_WINDOW` | `128000` | 模型上下文窗口，必须大于 `EGENT_LLM_MAX_TOKENS` |
| `EGENT_LLM_MAX_TOKENS` | `4096` | 单次输出硬上限 |
| `EGENT_LLM_REASONING_SUMMARY` | `auto` | `off`、`auto`、`concise`、`detailed`；非 reasoning 接口可设 `off` |
| `OPENAI_API_KEY` / `OPENAI_BASE_URL` | — / 官方地址 | OpenAI Responses API 凭据与端点 |
| `ANTHROPIC_API_KEY` / `ANTHROPIC_BASE_URL` | — / 官方地址 | Anthropic Messages API 凭据与端点 |
| `EGENT_SQLITE_PATH` | `./egent.db` | SQLite 数据库路径 |
| `EGENT_WORKDIR` | `.` | 文件与命令工具的默认工作目录 |
| `EGENT_LOG_PATH` | `./log/egent.log` | 运行日志文件 |
| `EGENT_TIMEZONE` | 系统时区 | 用于时间相关提示的时区 |

上下文管理：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `EGENT_CONTEXT_TRIGGER_RATIO` | `0.80` | 触发压缩的上下文占用比例，取值 `[0,1)` |
| `EGENT_CONTEXT_HEADROOM_RATIO` | `0.05` | 为输出预留的余量比例 |
| `EGENT_CONTEXT_RETAIN_RATIO` | `0.16` | 压缩后保留的近期历史比例 |
| `EGENT_TOOL_RESULT_MAX_BYTES` | `16384` | 送入模型的单条工具结果字节上限 |
| `EGENT_CONTEXT_SUMMARY_MAX_TOKENS` | `65536` | 摘要生成的输出上限 |

链路追踪：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `EGENT_TRACE_ENABLED` | `false` | 是否启用 OTLP 导出 |
| `EGENT_TRACE_OTLP_ENDPOINT` | `http://localhost:3377/api/public/otel` | Langfuse OTLP 端点 |
| `EGENT_TRACE_PUBLIC_KEY` / `EGENT_TRACE_SECRET_KEY` | 无 | Langfuse 项目密钥，用于 Basic 认证 |
| `EGENT_TRACE_SERVICE_NAME` | `egent` | OTel service name |
| `EGENT_TRACE_CAPTURE_CONTENT` | `true` | 为 `false` 时不写入提示词、模型输出和工具内容 |
| `EGENT_TRACE_SAMPLE_RATE` | `1` | 采样比例 |

## 终端界面

启动后直接描述任务并回车，Agent 会持续调用工具直到给出总结。

| 按键 | 作用 |
| --- | --- |
| `Enter` | 发送消息；轮次运行中则把内容注入下一步骤 |
| `Alt+Enter` | 输入换行 |
| `Esc` | 中断当前轮次（帮助面板打开时先关闭面板） |
| `Tab` | 运行中把草稿排入队列，等当前轮次结束后发送 |
| `PgUp` / `PgDn` / 滚轮 | 滚动 transcript |
| `Ctrl+U` / `Ctrl+D` | 输入框为空时上下翻半页 |
| 鼠标拖拽 | 选中 transcript 文本，松开即复制 |
| `?` | 显示快捷键帮助（输入框为空时生效） |
| `Ctrl+C` | 退出 |

界面在输入框上方显示灰色运行状态（启动中 / 运行中 + 耗时），工具调用以折叠块展示，
`edit`、`write` 完成后会显示一次结构化 diff 预览。

## 内置工具

工具实现在 `tools/`，注册入口为 `tools/registry.go`。

| 工具 | 作用 | 并发 |
| --- | --- | --- |
| `read` | 按 UTF-8 读取文本文件，支持 `offset`/`limit` 分段读取 | 安全 |
| `ls` | 列出目录直接内容，目录以 `/` 结尾 | 安全 |
| `find` | 按 glob 查找文件与目录，遵循根 `.gitignore` | 安全 |
| `grep` | 按正则搜索文件内容，返回路径、行号与上下文，跳过二进制文件 | 安全 |
| `bash` | 执行 shell 命令，合并返回 stdout 与 stderr | 独占 |
| `edit` | 对单个文件做精确文本替换，每处 `oldText` 必须唯一匹配 | 独占 |
| `write` | 创建或覆盖文件，自动创建父目录 | 独占 |

独占工具会打断并行批次；返回给模型的结果始终按原工具调用顺序排列。

## 架构

```text
main.go                启动与依赖装配
  ├── config/          环境变量加载、默认值与校验
  ├── llm/             OpenAI Responses / Anthropic Messages 适配
  ├── tools/           文件、搜索、命令工具与注册表
  ├── contextmgr/      上下文预算、裁剪与摘要压缩
  ├── agent/           Agent 接口、ReAct 循环、事件流、中间件
  ├── runtime/         会话与轮次生命周期、事件广播、子 Agent、输入注入
  ├── storage/sqlite/  连接、迁移执行器、实体仓储
  ├── observability/   OTLP / Langfuse 导出与观测中间件
  └── ui/tui/          Bubble Tea 终端界面
```

依赖方向：`domain` 保持独立；`contextmgr` 使用领域模型；`agent` 使用 `domain` 与
`contextmgr`；`runtime` 编排 `agent`。`llm`、`tools`、SQLite、`observability` 与
`ui/tui` 都是具体实现，通过 `main.go` 装配注入，核心执行层只依赖领域接口。

领域模型要点：`Session` 持续追加消息，`Turn` 是一次任务轮次，`Step` 是轮次内的一次
模型调用及其工具执行；`Message` 由 `Role` 和有序 `[]ContentPart` 组成，同一条助手消息
可同时包含文本、推理和工具调用。更细的约定见 [`AGENTS.md`](AGENTS.md)。

## 上下文管理

`contextmgr` 按模型窗口和输出上限计算预算：

1. 超过 `EGENT_CONTEXT_TRIGGER_RATIO` 时先裁剪工具结果副本（成组保留工具调用与结果）；
2. 仍超出则保留近期历史（`EGENT_CONTEXT_RETAIN_RATIO`），把更早部分交给模型生成摘要；
3. 摘要保存为 `ContextCompaction`，恢复历史时用 `domain.BuildVisibleMessages` 遮蔽被替代的原始消息。

消息日志中保留工具实际返回的完整内容，只有送入模型的副本会被裁剪。

## 可观测性

启用 `EGENT_TRACE_ENABLED=true` 并填好 Langfuse 密钥后，每次顶层轮次会成为一条 trace：

```text
Session
└── Trace = 一次顶层 Turn
    └── agent: main
        ├── chain: step → generation: llm / tool: bash
        └── chain: step → generation: llm
```

不依赖真实模型的验收命令：

```sh
go run ./cmd/trace-smoke
```

部署、字段映射和排障细节见 [`docs/observability.md`](docs/observability.md)。

## 开发与验证

```sh
CGO_ENABLED=0 go test ./...   # 单元测试
go vet ./...                  # 静态检查
go build ./...                # 构建全部包
gofmt -l .                    # 检查格式
```

并发、事件流、中间件或子 Agent 相关改动需要补跑竞态检查：

```sh
go test -race ./agent ./runtime ./tools
```

竞态检测需要支持的工具链和 CGO，不要与 `CGO_ENABLED=0` 混用。

开发规范（目录归属、领域模型约定、持久化边界、Go 注释与交付要求）统一写在
[`AGENTS.md`](AGENTS.md)，改动前请先阅读。项目级 Agent Skills 位于 `.agents/skills/`。

## 当前边界

- TUI 每次启动创建新会话，暂不支持从 SQLite 恢复既有 transcript。
- `runtime.ResumeTurn`、中断轮次恢复和真实审批协议尚未实现，界面不提供审批视图。
- 界面不展示 reasoning 摘要，只显示灰色运行状态；流式正文为纯文本，步骤完成后统一渲染 Markdown。
- 文件 diff 来自工具完成事件的结构化数据，暂不持久化，重启后无法从旧 transcript 还原。
- 图片和文件已有领域引用与元数据存储，但 LLM 适配器尚无附件内容解析链路。
- `EGENT_WORKDIR` 只是工具的默认工作目录，当前不构成文件系统沙箱。
