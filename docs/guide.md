<p align="center">
  <img src="../docs/assets/logo.svg" alt="egent" width="480">
</p>

[返回 README（中文版）](../README.zh-CN.md)

**完整使用指南：终端里的 coding agent，也是一个可复用的 Go Agent 框架。**

egent 在终端中运行 ReAct 循环：模型决定下一步，egent 调用文件、搜索与命令工具
执行真实操作，再把结果送回模型，直到任务完成或被中断。

执行内核只依赖 `domain` 定义的接口。模型提供商、工具、SQLite、终端界面和链路
追踪都在 `app/` 里装配注入，因此同一套循环既能直接作为命令行工具使用，也能
嵌入其他 Go 程序复用。项目仍在迭代，已实现能力与已知限制见[当前边界](#当前边界)。

## 目录

- [工作原理](#工作原理)
- [特性](#特性)
- [环境要求](#环境要求)
- [快速开始](#快速开始)
- [配置](#配置)
- [使用](#使用)
- [内置工具](#内置工具)
- [技能与 MCP](#技能与-mcp)
- [架构](#架构)
- [上下文管理](#上下文管理)
- [可观测性](#可观测性)
- [作为框架嵌入](#作为框架嵌入)
- [开发与验证](#开发与验证)
- [当前边界](#当前边界)
- [相关文档](#相关文档)

## 工作原理

```text
用户输入
   │
   ▼
Runtime ── 会话历史、轮次序号、事件广播
   │
   ▼
ReAct 循环 ──► 模型（OpenAI / Anthropic，流式）
   │              │
   │              ├── 文本、推理与摘要 ──► 流式事件 ──► TUI
   │              └── 工具调用 ──► 并行或独占执行 ──┐
   │                                               │
   └───────────────── 结果回填 ◄───────────────────┘
   │
   ▼
SQLite 消息日志 · 上下文压缩 · Langfuse trace
```

一轮任务由若干**步骤**组成，每个步骤是一次模型调用及其工具执行。轮次、步骤、
模型和工具四类中间件按注册顺序由外向内包装模型请求和工具调用，观测、限流与
日志都可以从这里接入。

## 特性

**执行内核**

- **ReAct 循环**：轮次（Turn）→ 步骤（Step）→ 模型调用与工具执行。单轮最大
  步骤数可配置，默认 20，当前 TUI 装配为 100。
- **工具并行**：并发安全的工具按批次并行执行（默认上限 10，TUI 装配为 8）。
  `edit`、`write` 独占执行并打断并行批次；`bash` 默认独占，只有显式传
  `parallel: true` 才参与并发。返回给模型的结果始终按模型发起调用的顺序排列。
- **四类中间件**：轮次、步骤、模型、工具中间件都实现同一个 `agent.Middleware`
  接口，嵌入 `agent.BaseMiddleware` 即可只覆盖需要的钩子。

**模型与上下文**

- **双提供商**：OpenAI Responses API 与 Anthropic Messages API，流式与非流式
  响应归一化为同一套领域类型。
- **模型请求重试**：主模型请求最多尝试 3 次（首次加 2 次重试），只重试临时
  网络故障、`408`、`409`、`429`、`5xx`，以及「正常结束却没有任何正文、工具调用
  或搜索结果」的空响应（网关抖动常见）；流式响应一旦输出过增量就不再重放。
  两个官方 SDK 的自动重试已关闭，由宿主统一控制次数；发生重试时 TUI 状态栏
  会动态显示下一次尝试序号和退避时间。
- **上下文预算**：按模型窗口估算 token，裁剪工具结果、投影历史，并在超出阈值
  时生成压缩检查点。
- **流式合并**：连续同类型 delta 先合并再批量发布，避免高频增量拖慢终端渲染。

**会话与运行时**

- **持久化会话**：SQLite（纯 Go 驱动，无 CGO）+ Goose 版本化 SQL 迁移；消息日志
  只追加，不覆盖历史。会话同时记录 Agent 类型和有序函数工具引用，恢复时从
  当前工具目录解析，已不存在的工具跳过；`web_search` 仍按当前配置决定。
- **非交互执行**：`egent -p "<prompt>"` 不启动界面直接跑一轮，正文写标准输出，
  过程与终态写标准错误，退出码固定（`0` 完成、`1` 失败、`2` 用法错误、`130` 中断）。
  提示词可以走参数、标准输入或 `--session` 延续，适合脚本、CI 和其他程序化调用；
  它和 TUI 共用同一份装配，产出的会话也能在 TUI 里按 `Tab` 接续。
- **事件流**：Agent 使用单消费者事件流，Runtime 将其广播为会话订阅。慢订阅者
  缓冲耗尽时只关闭该订阅，不阻塞执行主循环。
- **输入注入与子 Agent**：运行中的轮次可以接收补充输入；Runtime 支持创建独立
  会话的子轮次，父子 Agent 通过统一的 `send_message` 工具互发消息，子 Agent
  在结束前用同一工具发送最终报告。当前固定为主 Agent/子 Agent 两层，子 Agent
  不能再创建子 Agent。

**可扩展能力**

- **Agent Skills**：从会话工作目录的 `.agents/skills` 和用户 `~/.agents/skills` 发现
  `SKILL.md`，把「名称 + 一行说明」清单注入运行时上下文，正文由 `skill` 工具按需
  加载，避免一次性撑大提示词。会话在别的目录创建时，清单、正文加载和 `/` 菜单都
  跟着那个目录走。
- **MCP 服务器**：通过 `~/.egent/mcp.json` 接入 stdio 与 streamable HTTP 两类
  MCP 服务器，其工具自动注册为 `mcp__<server>__<tool>`，与内置工具共用并发、
  裁剪和持久化流程。

**终端与可观测性**

- **终端界面**：流式输出、Markdown 渲染、工具结果折叠、文件 diff 预览，以及
  覆盖整个界面的鼠标拖选复制。`Ctrl+V` 可直接读取剪贴板图片；终端把图片
  粘贴成文件路径时也会自动读取，并在输入正文中生成 `[图片1]` 引用随消息发送。
  按 `Tab` 打开会话切换器，按项目目录分组列出最近的会话和运行状态（子代理
  会话缩进挂在所属主会话下面），可以直接切到另一段对话继续工作；输入 `/`
  可打开命令菜单：`/clear` 清空界面并开始新会话，`/exit` 直接退出进程。
  新会话在首条消息发送时创建，并用这条消息当会话标题，仅打开后退出不会留下
  空会话。
- **链路追踪**：通过 OTLP/HTTP 把 agent、step、generation、tool 层级 trace
  发送到 Langfuse。

## 环境要求

- npm 安装：Node.js 18 及以上；从源码构建：Go 1.24.2 及以上（以 `go.mod` 为准）
- 可用的模型接口与 API Key（OpenAI 或 Anthropic 兼容端点）
- `bash`（`bash` 工具通过 `bash -lc` 执行命令）；Windows 需要 Git Bash 或 WSL

项目使用纯 Go SQLite 驱动，不需要 CGO，也不需要本地 C 编译器。

## 快速开始

### 通过 npm 安装

已发布平台为 macOS、Linux 与 Windows 的 x64、arm64：

```sh
npm install -g @jiawei666/egent
egent
```

首次运行会自动创建 `~/.egent/config.json`（权限 `0600`），填写 `llm.api_key`
后再运行 `egent`；`llm.model` 可以不填，启动时按 `EGENT_LLM_MODEL`、本机选中
记录、提供商模型列表第一项的顺序确定，之后用 `/model` 随时切换。也可以用 `egent config init` 提前生成或重建模板。配置、会话数据库和日志默认都在 `~/.egent` 下，不依赖
当前目录。

### 从源码运行

```sh
git clone https://github.com/jiawei666/egent.git
cd egent
cp .env.example .env
```

编辑 `.env`，至少补齐协议和凭据：

```text
EGENT_LLM_PROVIDER=openai      # 或 anthropic
EGENT_LLM_API_KEY=sk-...       # OpenAI 和 Anthropic 协议共用
EGENT_LLM_MODEL=gpt-5-codex    # 可选，留空则按模型列表自动选择
```

`EGENT_LLM_BASE_URL` 可选；留空时使用所选协议的官方地址。OpenAI 兼容地址通常
需要包含 `/v1`，Anthropic 兼容地址按其接口要求填写。

然后启动：

```sh
go run .
```

也可以先构建再运行：

```sh
go build -o egent .
./egent
```

未配置路径时，会话数据库（含 WAL/SHM 文件）和运行日志写入 `~/.egent/`
下的 `egent.db` 与 `log/egent.log`，可用 `EGENT_SQLITE_PATH`、`EGENT_LOG_PATH`
或配置文件改到别处。开发模式（当前目录有 `.env`）的运行日志默认落在当前目录
的 `log/egent.log`，避免和已安装版本写同一个文件。

## 配置

配置由 `config.Load` 统一读取，分两种模式：

- **开发模式**：当前目录存在含 `EGENT_` 变量的 `.env` 时，只读取进程环境变量
  和该 `.env`，不读取也不创建 `~/.egent/config.json`。
- **用户模式**：没有上述 `.env` 时，首次启动自动创建 `~/.egent/config.json`
  （权限 `0600`），之后从该文件读取；已有文件不会被模板覆盖。

两种模式下进程环境变量都优先，空字符串视为未设置。`egent config init`
用于提前生成或重建模板（`--force` 覆盖已有文件）。用户配置是 JSON，段名和
字段如下：

```json
{
  "timezone": "local",
  "llm": {
    "provider": "openai",
    "subagent_model": "",
    "api_key": "sk-...",
    "base_url": "",
    "web_search": false
  },
  "storage": {
    "database": "~/.egent/egent.db",
    "log": "~/.egent/log/egent.log"
  },
  "tools": {"workdir": "."},
  "agent": {"step_budget_warnings": [100, 250, 450, 700, 1024]},
  "context": {
    "trigger_ratio": 0.8,
    "headroom_ratio": 0.05,
    "retain_ratio": 0.16,
    "tool_result_max_bytes": 16384,
    "summary_max_tokens": 65536
  }
}
```

`observability` 段不在模板里：链路追踪默认关闭，普通安装（包括 npm 安装）
用不到它。需要上报时往配置文件里手写这一段，字段见下方表格，或者直接用
`EGENT_TRACE_*` 环境变量。

配置文件字段与环境变量一一对应：

| 配置文件字段 | 环境变量 |
| --- | --- |
| `timezone` | `EGENT_TIMEZONE` |
| `llm.provider` | `EGENT_LLM_PROVIDER` |
| `llm.model` | `EGENT_LLM_MODEL` |
| `llm.subagent_model` | `EGENT_LLM_SUBAGENT_MODEL` |
| `llm.api_key` | `EGENT_LLM_API_KEY` |
| `llm.base_url` | `EGENT_LLM_BASE_URL` |
| `llm.web_search` | `EGENT_WEB_SEARCH_ENABLED` |
| `storage.database` | `EGENT_SQLITE_PATH` |
| `storage.log` | `EGENT_LOG_PATH` |
| `tools.workdir` | `EGENT_WORKDIR` |
| `agent.step_budget_warnings` | `EGENT_AGENT_STEP_BUDGET_WARNINGS` |
| `context.trigger_ratio` | `EGENT_CONTEXT_TRIGGER_RATIO` |
| `context.headroom_ratio` | `EGENT_CONTEXT_HEADROOM_RATIO` |
| `context.retain_ratio` | `EGENT_CONTEXT_RETAIN_RATIO` |
| `context.tool_result_max_bytes` | `EGENT_TOOL_RESULT_MAX_BYTES` |
| `context.summary_max_tokens` | `EGENT_CONTEXT_SUMMARY_MAX_TOKENS` |
| `observability.enabled` | `EGENT_TRACE_ENABLED` |
| `observability.endpoint` | `EGENT_TRACE_OTLP_ENDPOINT` |
| `observability.public_key` | `EGENT_TRACE_PUBLIC_KEY` |
| `observability.secret_key` | `EGENT_TRACE_SECRET_KEY` |
| `observability.service_name` | `EGENT_TRACE_SERVICE_NAME` |
| `observability.capture_content` | `EGENT_TRACE_CAPTURE_CONTENT` |
| `observability.sample_ratio` | `EGENT_TRACE_SAMPLE_RATE` |

路径字段支持 `~` 开头。配置文件写错字段名会直接报错，不会静默忽略。
完整的 `.env` 模板见 [`.env.example`](../.env.example)。

### 模型与运行

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `EGENT_TIMEZONE` | 系统时区 | IANA 时区名或 `local`，用于时间相关提示 |
| `EGENT_LLM_PROVIDER` | `openai` | `openai` 或 `anthropic` |
| `EGENT_LLM_MODEL` | 无 | 显式指定模型；留空时按选中记录和模型列表决定 |
| `EGENT_LLM_SUBAGENT_MODEL` | 无 | 子 Agent 模型；留空跟随主 Agent 当前模型 |
| `EGENT_LLM_API_KEY` | 无（必填） | 当前协议共用的 API 凭据 |
| `EGENT_LLM_BASE_URL` | 官方地址 | 当前协议兼容端点，留空使用官方地址 |
| `EGENT_SQLITE_PATH` | `~/.egent/egent.db` | SQLite 数据库路径 |
| `EGENT_WORKDIR` | `.` | 文件与命令工具的默认工作目录 |
| `EGENT_WEB_SEARCH_ENABLED` | `false` | 启用提供商原生联网搜索，复用模型凭据 |
| `EGENT_LOG_PATH` | `~/.egent/log/egent.log`（开发模式 `./log/egent.log`） | 运行日志文件，自动创建父目录并以追加方式写入 |

### 启动选模与切换

启动时向提供商拉取一次可用模型列表（OpenAI 兼容接口与 Anthropic Messages
接口的 `/models`），按以下顺序决定使用哪个模型：

1. `EGENT_LLM_MODEL` 环境变量；
2. `~/.egent/state.json` 里上次选中的模型；
3. `config.json` 中遗留的 `llm.model`（旧配置兼容，模板不再生成）；
4. 模型列表的第一项。

列表取不到且前三种都没有值时，启动直接报错并提示检查网络或设置
`EGENT_LLM_MODEL`。选中结果写入 `state.json`（权限 `0600`，只由程序读写，
不碰手写的 `config.json`）；开发模式下不读写该文件。

TUI 里用 `/model` 打开模型选择面板，选中后立即写入记录并刷新底部栏。切换只
影响下一轮：正在运行的轮次已经构建好 Agent，会按原模型跑完，避免同一轮次跨
模型续写上一模型的推理数据。上下文预算按当前模型的窗口重新计算，token 估算
的校准比例在切换时重置。

上下文窗口由内置模型表按模型名解析：主流国内外模型族使用校准值，其余模型
使用随程序发布的 models.dev 精确快照；快照中同一模型在不同网关窗口不一致时
取较小值，未知模型使用 `1000000`（100 万）保守默认值。运行时不会请求模型目录
接口，也不依赖外部配置文件。单次输出上限固定为 `32768`，不需要用户配置。模型
响应因达到输出上限、工具参数无法解析、暂停或未知原因提前结束时，保留已生成
的安全文本，不执行该响应中的工具调用，并通过运行时反馈让模型自行决定后续
步骤。启动时会校验提供商类型、模型名和各比例的取值范围；不合法时直接报错
退出，不会带着错误配置运行。

### 轮次步数预算

单个轮次没有固定的步数硬停，而是按阈值逐级提醒模型评估收尾：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `EGENT_AGENT_STEP_BUDGET_WARNINGS` | `100,250,450,700,1024` | 逗号分隔的升序步数阈值，每项至少为 `2` |

命中阈值时注入一条 `Agent` 来源的运行时提示，说明已用步数、剩余步数，要求
模型自行判断是否收尾，不阻断工具调用。最后一项是本轮硬停点：该步不再向模型
提供任何工具，模型只能写出收尾正文，因此轮次以正常结果结束而不是报错。首项
默认取旧版硬停步数，原本能跑完的轮次不会收到提醒。启动时校验阈值非空、严格
递增且每项不少于 `2`，不合法直接报错。

同一工具配合同一参数（键顺序无关）连续重复时，另按第 3、6 次注入同类
提示，说明重复的工具、次数和参数，仍然只提醒不阻断。成功调用 `send_message`
或用户插话会重置计数。这两组阈值都不改变工具集合，只有步数预算的末项会禁用
工具。

### 上下文管理

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `EGENT_CONTEXT_TRIGGER_RATIO` | `0.80` | 触发压缩的上下文占用比例，取值 `(0,1]` |
| `EGENT_CONTEXT_HEADROOM_RATIO` | `0.05` | 为输出预留的余量比例，取值 `[0,1)` |
| `EGENT_CONTEXT_RETAIN_RATIO` | `0.16` | 压缩后保留的近期历史比例，取值 `[0,1)` |
| `EGENT_TOOL_RESULT_MAX_BYTES` | `16384` | 送入模型的单条工具结果字节上限 |
| `EGENT_CONTEXT_SUMMARY_MAX_TOKENS` | `65536` | 摘要生成的输出上限 |

### 链路追踪

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `EGENT_TRACE_ENABLED` | `false` | 是否启用 OTLP 导出 |
| `EGENT_TRACE_OTLP_ENDPOINT` | `http://localhost:3377/api/public/otel` | Langfuse OTLP 端点 |
| `EGENT_TRACE_PUBLIC_KEY` / `EGENT_TRACE_SECRET_KEY` | 无 | Langfuse 项目密钥，必须成对设置，用于 Basic 认证 |
| `EGENT_TRACE_SERVICE_NAME` | `egent` | OTel service name |
| `EGENT_TRACE_CAPTURE_CONTENT` | `false` | 为 `false` 时不写入提示词、模型输出和工具内容；`.env.example` 中显式设为 `true` |
| `EGENT_TRACE_SAMPLE_RATE` | `1` | 根 trace 采样比例，取值 `[0,1]` |

## 使用

启动后直接描述任务并回车，Agent 会持续调用工具，直到给出总结。

| 按键 | 作用 |
| --- | --- |
| `Enter` | 发送消息；轮次运行中则把内容注入下一步骤 |
| `Alt+Enter` | 输入换行 |
| `Ctrl+V` | 读取剪贴板图片或图片路径并生成 `[图片N]` 引用；没有图片时粘贴剪贴板文本 |
| `/` | 打开斜杠命令菜单，分「系统」和「技能」两组；系统命令有 `/clear`、`/compact`、`/model`、`/exit` |
| `Esc` | 中断当前轮次；菜单或会话切换器打开时先收起整层面板 |
| `Tab` | 打开 / 关闭会话切换器；斜杠命令菜单中补全当前选择（不会发送或排队草稿） |
| `Delete` | 会话切换器中关闭选中的会话，关闭后不再出现在列表里 |
| `Home` / `End` | 跳到 transcript 顶部 / 底部 |
| `PgUp` / `PgDn` / 滚轮 | 滚动 transcript |
| `Ctrl+U` / `Ctrl+D` | 输入框为空时上下翻半页 |
| 鼠标拖拽 | 选中整个界面中的文本（含输入框和底部栏），松开即复制 |
| `?` | 显示快捷键帮助和 session/turn/log 标识（输入框为空时生效） |
| `Ctrl+C` | 输入框有草稿（含已附加图片）时清空草稿；草稿为空时连续按两次才退出（中间有 3 秒窗口和提示） |

输入 `/` 后使用上下键选择命令并回车确认。`/clear` 会关闭当前会话、清空
transcript 并回到空白界面，下一条消息发送时再创建新会话；轮次运行中不会执行。
`Tab` 打开会话切换器：列表第一行是「+ 新建会话」，选中后输入会话目录（默认
当前目录，`Tab` 补全目录，补全后自动带上 `/`，`Enter` 新建、`Esc` 退回列表）。
下面是最近的会话，按工作目录分组，组内按更新时间倒序排列；子代理会话缩进一层，
用 `└` 分支挂在所属主会话下面。当前会话用强调色标题和 `current` 标记区分（只展示
不可选），运行中的会话（含当前会话）在行首用呼吸的小圆点标记，空闲会话不留
占位符。面板打开期间每 2 秒刷新一次这个列表，
后台会话开始或结束都会当场反映出来；`↑↓` 选择、`Enter` 切换、`Delete` 关闭
选中的会话、`Tab` 或 `Esc` 收起面板。关闭只写会话的 `closed_at`，历史仍留在
SQLite 里，但关闭后不再出现在列表中。切换会话不会中断原来正在跑的轮次，切回去依然能看到它的最新状态。切换时
会读取 SQLite 中的原始消息，在当前固定大小的 transcript 视口中重绘用户消息、
助手正文和工具结果，随后可以直接发送新消息继续该会话；切到运行中的会话时
`Esc` 取消和 `Tab` 排队会直接对该轮次生效。空会话不出现在列表中，当前会话只
展示不可选；选中子代理会话时会使用它持久化的 Agent 类型和工具引用，从子会话打开
切换器仍能看到所属主会话和它的兄弟子会话，直接切回去即可。
主 Agent 通过 `subagent` 启动子代理，用 `send_message` 追加指令，用
`close_subagent` 结束并移除子代理。父子 Agent 共用 `send_message`：`target`
填 `parent`/`main` 时发给自己的父 Agent，填子轮次标识时发给对应子代理。
Runtime 只按目标轮次投递，不校验父子归属；子 Agent 因此可以随时向主 Agent
汇报进度、提问或补充结果，并且可以多次发送。
命令菜单出现时，`Tab` 会把当前高亮命令补全到输入框，但不会直接执行。

输入 `/` 会列出系统命令和本次启动发现的技能，菜单按「系统」「技能」分组；
继续输入可过滤候选，系统命令按前缀匹配，技能按名称子串匹配（只键入 `release`
也能找到 `egent-npm-release`）。`↑↓` 选择、`Enter`（或 `Tab`）把选中项补全到
输入框，`Esc` 取消。技能补全为 `/技能名 `，接着描述任务再发送，例如
`/egent-npm-release 发布 0.4.0`。只有整段输入以 `/` 开头且不含空白时才会弹出菜单。

`/compact` 主动压缩上下文：它保留最近几轮对话，把更早的轮次替换成一段检查点
摘要，不启动轮次，运行中的轮次会拒绝执行。与自动压缩相比，它的触发条件是
「还有更早的轮次」而不是「超出窗口阈值」，所以在 100 万 token 窗口这种阈值很高
的模型上也能手动清理历史。保留多少由上下文管理器按自动压缩同一套规则决定：最近历史按窗口的 16%
原样保留，更早的交给摘要，只有一轮历史时提示无需压缩。
启动界面本身不会写入会话记录；只有发送第一条非空消息时才创建新会话并启动
首轮，因此反复打开后直接退出不会堆积空会话。

界面由一块固定高度的 transcript 视口组成，内容在视口内部持续增长并滚动：

- **对话内容**：欢迎字标作为首块保留在会话顶部，和用户输入、助手回复一起
  滚动；首次输入只向下方追加内容，不会推动字标。字标随终端宽度切换，助手
  正文以 Markdown 渲染，工具调用以折叠块展示，普通结果只保留固定行数预览，
  `edit`、`write` 完成后显示一次结构化 diff 预览；新增和删除行使用整行绿色、
  红色底纹，不展示 `@@` hunk 头。历史用户输入用一层半透明底色条展示：
  底色由终端背景混入少量浅色（浅色终端混入深色）得到，上下内边距和文字
  共用同一块底色并铺满终端宽度，文字沿用正文色，不再有箭头、横线或反相
  色块；代码块、菜单选中行和 diff 增删行使用同一套混合规则，只是不透明度
  更高。
- **运行状态行**：位于输入框上方单独一行。运行中左侧显示转圈动画，随后是
  运行状态、耗时（`1m 32s`）、重试进度和最新推理摘要（没有摘要时改为原始
  思考的最新一行）；成功完成后同一行显示 `Worked for 1m 5s • 13:15`，
  即本轮总耗时和完成时刻；排队提示保持静态。空闲时这一行不显示。
- **待插入插话**：运行中发送的消息不会立刻变成用户输入，而是先在运行状态行
  上方多出一行 `[steer] <内容>`：`[steer]` 用主色加粗，正文暗灰，不铺底色，
  与已提交的用户色块明确区分。只有 Runtime 把消息真正写进消息日志
  （`input_injected` 事件）或被升级进新轮次后，才落成普通用户输入块；未被
  注入时整行转为红色并追加「未插入」。按 `Esc` 取消轮次时，未插入的插话会
  顺着开启新轮次，不会凭空消失。
- **输入框上边框**：圆角输入框使用普通上边框，不再内嵌耗时；运行状态和
  完成信息都在上方那一行。
- **底部信息行**：输入框下方保留模型名和右对齐工作目录，并在下一行左侧
  显示上下文占用（`CTX ███░░░░░░░ 32%`）、右侧右对齐当前 git 分支；
  窄终端先省略进度条只保留百分比，分支过长时截断。
- **底部输入组件**：无底色圆角输入框，聚焦时边框使用主色、失焦回到淡色，
  最多显示 10 行；超出时首行显示 `...`，底部保留最新内容。输入组件位于
  transcript 尾部，与上方对话之间保留一行间隔，向上翻历史时会一起滚出
  视口；在历史位置开始输入会先回到底部。内容视口高度由终端高度固定，
  历史增长和会话恢复只会增加视口内部可滚动内容，不会扩大终端布局。
  已附加的图片在输入正文中显示为 `[图片N]`，多张图片为
  `[图片1][图片2]`；删除正文中的引用后，对应图片不会随消息发送。文档历史
  占位使用 `[文档N]`。

上下文压缩发生时，界面会插入一条 “Context compacted” 通知；压缩失败同样会显式
提示，不会静默丢弃历史。

### 无头模式

不开终端界面、只跑一轮时用 `-p/--print`，它和 TUI 共用同一套装配：

```sh
egent -p "修复构建失败"
egent -p --session session_abc "接着上一轮继续改"
egent -p -v --cwd ../other-repo "给这个仓库加一个 README"
git diff | egent -p -            # 从标准输入读提示词
egent -p -- "-请把这里改成异步"   # 提示词本身以连字符开头
```

| 选项 | 作用 |
| --- | --- |
| `-p, --print` | 进入一次性执行模式；提示词作为位置参数给出，选项写在它之前 |
| `--cwd <dir>` | 工具使用的工作目录，等价于 `EGENT_WORKDIR` |
| `--session <id>` | 继续一个既有会话 |
| `-v, --verbose` | 把工具调用和推理摘要写到标准错误 |

提示词写 `-` 表示从标准输入读取；本身以连字符开头时用 `--` 转义。选项必须写在
提示词之前（`egent -p -v "..."`），写在后面会报用法错误。

助手正文写标准输出，过程信息和终态写标准错误，结束时固定打印一行
`session <id> turn <n> <status>`。退出码固定为 `0` 完成、`1` 失败、`2` 用法错误、
`130` 被中断，方便脚本与 CI 判定结果；会话同样可以在 TUI 里按 `Tab`
切换过去。

需要在仓库内联调时，也可以直接用测试入口：

```sh
EGENT_HEADLESS_PROMPT="修复构建失败" go test ./entry/headless -run TestRun -v -timeout 0
```

未设置 `EGENT_HEADLESS_PROMPT` 时用例直接跳过，因此常规 `go test ./...` 不会调用
模型。`EGENT_SQLITE_PATH`、`EGENT_LOG_PATH` 可以指定数据库和日志位置：相对路径按
进程工作目录解析，多进程采样时请显式指定，否则不同目录下看不到同一个会话。

### 本地评测

`eval/` 提供一套可反复运行的小回归集，用来判断改了提示词、工具或上下文策略后
能力有没有变差：

```sh
export EGENT_LLM_API_KEY=...      # 以及可选的 BASE_URL / MODEL
eval/run.sh                       # 跑全部题目
eval/run.sh --task add-cli-flag --repeat 3
```

每题在独立工作区、独立 HOME 和清空后的进程环境里各跑一次，再用题目自带的
`check.sh` 判定，结果按运行写一行 JSONL。口径、题目格式和失败分析见
[`eval/README.md`](../eval/README.md)。

装配由 `app/` 包提供，TUI 与无头入口共用同一份依赖装配；两者都自己组合
`CreateSession`、`SubscribeSession`、`StartTurn` 和事件消费，`runtime` 不为前端
额外包一层会话句柄。

## 内置工具

工具实现在 `adapters/tools/`，注册入口为 `adapters/tools/registry.go`。

| 工具 | 作用 | 并发 |
| --- | --- | --- |
| `read` | 读取 UTF-8 文本、图片或 PDF；文本支持 `offset`/`limit`，图片和 PDF 作为工具结果附件 | 安全 |
| `grep` | 按正则搜索文件内容，返回路径、行号与上下文，跳过二进制文件 | 安全 |
| `bash` | 执行 shell 命令，合并返回 stdout 与 stderr；`parallel: true` 时才允许并发 | 默认独占 |
| `edit` | 对单个文件做精确文本替换，每处 `oldText` 必须唯一匹配 | 独占 |
| `write` | 创建或覆盖文件，自动创建父目录 | 独占 |

另有 `skill` 工具（`skills/`）按名称加载技能正文，MCP 工具（`mcp/`）按配置注册，
见 [技能与 MCP](#技能与-mcp)。

`read` 的文本输出限制为 2000 行或 50KB（从头读取，超出时提示用 `offset` 继续）；
图片会限制原始大小、像素和边长，必要时缩放并编码为 data URL；PDF 上限 10MB，
以裸 base64 作为文档附件返回。`offset` 和 `limit` 只适用于文本文件。
`bash` 保留末尾 2000 行或 50KB，并支持可选的 `timeout` 秒数。独占工具会打断并行
批次，安全工具可以并发，但最终返回给模型的结果仍按模型发起调用的顺序排列。
`bash` 默认独占：只有模型在同一条回复里多条命令彼此独立（只读、目标不重叠、没有
构建缓存或锁冲突）时才应传 `parallel: true`，否则依赖顺序会被打乱。
目前只有 `bash` 设置工具级执行超时：默认 3 分钟，可通过 `timeout` 参数延长到
最多 1 小时。其他工具不设置额外超时，但仍会响应轮次取消。`bash` 超时会作为
错误工具结果交回模型决策，不会直接终止轮次。

### 联网搜索

`web_search` 不是本地工具。开启 `EGENT_WEB_SEARCH_ENABLED=true` 后，egent 在模型
请求中附加提供商原生的服务端搜索能力：OpenAI Responses 使用 `web_search`，
Anthropic Messages 使用 `web_search_20250305` server tool。搜索由提供商执行，
复用当前模型凭据，不需要额外的搜索 API key。

返回的来源会归一化为 `web_search` 消息分段并持久化，在 transcript 末尾以 Sources
展示；跨轮回传时跳过这些服务端块，避免重复搜索。该能力要求实际端点支持对应
原生工具，OpenAI 兼容网关和 Anthropic 兼容服务不一定都支持。

## 技能与 MCP

### Agent Skills

技能按**会话工作目录**解析，而不是固定在启动目录：在 A 目录启动 egent、再在 B 目录
新建会话时，B 的 `.agents/skills` 会进上下文，B 的 `AGENTS.md` 以路径形式列出
（正文由模型自己读）。按优先级扫描
两类技能根目录：

1. `~/.agents/skills`（用户级，优先级最低）
2. 从仓库根目录到会话工作目录逐层的 `.agents/skills`，越靠近工作目录优先级越高

每个根目录只扫描直接子项：含 `SKILL.md` 的子目录，或根目录下的单个 `.md` 文件。
`SKILL.md` 使用 `---` 围栏的 frontmatter，`name`（小写 kebab-case）和
`description` 必填；其余字段被忽略，嵌套字段不影响解析，`name` 也不要求与目录名
一致。同名技能以后发现的为准，单个文件不合法只记录告警并跳过，不影响其他技能。

技能清单以 `## Skills` 小节注入运行时上下文，只包含名称和一行说明（折叠换行并
截断到 400 字）。用户在输入框输入 `/` 可以直接从这份清单里选一个技能，选中后得到
`/技能名` 的引用。

发送时 `/技能名` 会被展开：宿主读出该技能的 `SKILL.md`，在用户消息之后追加一条
独立的 `user` 消息，内容形如

```
<skill>
<name>egent-npm-release</name>
<path>/abs/path/.agents/skills/egent-npm-release/SKILL.md</path>
正文…
</skill>
```

模型因此不需要再调用工具就能开始执行，省掉一次往返。正文超过 8 KB 会截断并留下
说明；未配置技能、名称拼错或只有 `/` 前缀时不产生额外消息。任务描述**隐式**匹配
某个技能时不会展开，模型仍调用 `skill` 工具按需加载。
正文在每次调用时重新读取，编辑后无需重启；清单按会话目录扫描一次并缓存，新增
技能需要重启会话。

### MCP 服务器

MCP 服务器配置在独立文件 `~/.egent/mcp.json`，可用 `EGENT_MCP_CONFIG` 指向其他
路径。开发模式和用户模式都会读取它，文件不存在表示不启用；字段未知时直接报错。

```json
{
  "startup_timeout_seconds": 45,
  "tool_timeout_seconds": 120,
  "servers": {
    "filesystem": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "."]
    },
    "remote": {
      "url": "https://mcp.example.com/mcp",
      "headers": {"Authorization": "Bearer {{MCP_TOKEN}}"}
    }
  }
}
```

顶层字段对全部服务器生效：

| 字段 | 说明 |
| --- | --- |
| `startup_timeout_seconds` | 握手与首次工具发现的超时，默认 30 秒，必须大于 0 |
| `tool_timeout_seconds` | 单次工具调用超时，默认 60 秒；`0` 表示只受轮次取消约束 |

服务器条目字段：

| 字段 | 说明 |
| --- | --- |
| `enabled` | 是否启用该服务器，默认 `true` |
| `transport` | `stdio` 或 `http`，留空时按 `command` / `url` 推断 |
| `command`、`args`、`cwd` | stdio 传输的子进程命令、参数和工作目录；子进程继承 egent 的进程环境变量 |
| `url`、`headers` | http 传输的端点与请求头 |
| `enabled_tools`、`disabled_tools` | 工具白名单与黑名单，`disabled_tools` 最后生效 |

`command`、`args`、`cwd`、`url` 和 `headers` 的值都支持 `{{VAR}}` 引用环境变量，
在加载配置时展开，因此凭证不需要写进 `mcp.json`：

```json
{
  "servers": {
    "github": {
      "command": "{{NPX}}",
      "args": ["-y", "@modelcontextprotocol/server-github"],
      "headers": {"Authorization": "Bearer {{GITHUB_TOKEN}}"}
    }
  }
}
```

两类字段的缺值行为不同，取决于缺了之后还能不能正常连接：

- `command`、`args`、`cwd`、`url` 引用的变量未设置时**直接报错**——少了这些值，
  命令会变形或连到错误端点，静默继续只会更难排查。
- `headers` 引用的变量未设置时**丢弃整条请求头**——不发这个头通常仍能连上，而
  发 `Bearer ` 这种残缺值只会被服务端拒绝。

占位符本身写错（`{{TOKEN`、`{{1TOKEN}}`）在两种字段上都直接报错，避免把字面量
当成凭证发出去。

展开只做一次：变量值里的 `{{...}}` 不会被继续展开。

stdio 子进程通过 `exec` 直接启动，**不经过 shell**，因此 `command` 只能放一个
可执行文件路径，参数一律放进 `args`；`|`、`&&`、引号都不会被解释。变量值本身
带空格没有问题（它仍然是一个路径或一个参数），但不要把两个值拼进 `command`：

```json
{"command": "{{NPX}} {{FLAGS}}", "args": []}   // 错：会去找名为 "npx -y" 的文件
{"command": "{{NPX}}", "args": ["{{FLAGS}}"]}  // 对
```

启动时并发连接全部已启用服务器，「连接成功且首次列出工具完成」才算就绪。连不上
或列工具失败的服务器只跳过其工具，不阻断启动；配置本身非法（缺少 `command`、
`url`，传输方式不认识等）则直接报错，不静默忽略。加载结果展示在 TUI 欢迎页上（字标下方的第一块，随对话内容一起上移）：

```text
MCP 2 个服务器 · 20 个工具
MCP 未连接：github（mcp: connect server "github": executable file not found in $PATH）
```

就绪的服务器只报数量和工具数，未连上的逐条列出原因，避免 MCP 失败变成无声降级；
进程日志里同时留有告警。窄屏下过长的失败原因会被截断。

工具在模型侧的命名是 `mcp__<server>__<tool>`；服务器名限定
`^[A-Za-z0-9_-]{1,32}$`，合并后超过 64 个字符或含非法字符时会清理并追加 12 位
稳定哈希，避免不同服务器的同名工具互相覆盖，调用时仍使用服务器侧原始工具名。

并发判定沿用通用规则：默认独占，只有工具自己声明 `readOnlyHint` 时才允许与其他
工具并发。并发能力以工具为单位判定，不提供服务级开关——同一个第三方服务器的不同
工具是否可并发往往不一样，服务级开关只能整体放开或整体收起。

工具结果按 text、image、audio、resource、resource_link 分类投影：文本原样拼接，
图片经 `pkg/imageproc` 缩放后作为图片附件，音频、二进制资源和未知类型降级为显式
文本说明，`isError` 保留为失败结果。

MCP 的 resources 订阅、prompts、sampling、elicitation 和 roots 暂未实现；客户端
不向服务器声明这些能力。工具列表变更通知也不做自动刷新，修改服务器配置后需要
重启 egent。

## 架构

```text
main.go                   入口：进程生命周期、装配与启动
entry/cli/                命令行：子命令分发、-p 选项解析、帮助与版本
entry/headless/           非交互单轮执行：-p/--print 的实现（正文进 stdout）
app/                      启动装配：日志、数据库、模型、工具、技能、MCP、观测
contract/                 消费侧契约：Client、EventStream、Options、MCPLoadResult
config/                   环境变量、默认值与校验（叶子）
domain/                   会话、消息、轮次、事件、模型与工具协议、仓储接口（叶子）
core/agent/               Agent 接口、ReAct 循环、事件流、四类中间件
core/contextmgr/          token 预算、工具结果裁剪、历史投影与摘要压缩
core/runtime/             会话与轮次生命周期、事件广播、输入注入、子 Agent
adapters/llm/             OpenAI Responses / Anthropic Messages 适配
adapters/mcp/             MCP 客户端、工具命名与结果投影
adapters/tools/           read、grep、bash、edit、write
adapters/storage/sqlite/  SQLite 连接、Goose 迁移、实体仓储
adapters/observability/   OTLP / Langfuse 导出与观测中间件
prompts/                  系统提示词模板、运行时上下文和 AGENTS.md 注入
skills/                   Agent Skills 发现、清单渲染与 skill 工具
ui/tui/                   Bubble Tea 终端界面
pkg/errors/               可跨包匹配的哨兵错误
pkg/imageproc/            图片尺寸预算、缩放和 data URL 编码
pkg/workspace/            仓库根目录与逐层目录解析
```

依赖方向只有一条：外层可以依赖内层，内层不许回头依赖外层。目录顺序即层次——
`domain`、`config`、`pkg` 是叶子；`core/`（`agent`、`contextmgr`、`runtime`）是执行层，
只依赖 `domain` 并在层内互相依赖；`adapters/` 是实现层，只依赖内层接口且彼此不许
互相依赖；`contract/` 是消费侧契约；`app/` 是唯一装配点；`entry/` 与 `ui/` 是最外层。
核心执行层不直接引入提供商 SDK、OTel、GORM 或终端 UI：这些只出现在
`adapters/` 各自负责的包里。子 Agent 工具放在 `core/runtime/subagent.go`，避免通用
`tools` 包反向依赖编排层。这条方向由 `guardrail/layering_test.go` 按层判定。

### 系统指令与运行时上下文

`prompts` 在启动时生成稳定的系统提示词。每次模型请求还会把运行时上下文作为
独立 `user` 消息放在会话消息之前，内容包括当前工作目录、操作系统与架构、`bash`、
时区、技能清单，以及从仓库根目录到当前目录的 `AGENTS.md` **路径**：正文不拼接，
由模型动手前自己读，更具体的文件排在后面。跳过不拼正文是为了让“读没读、读的是哪版”
看得见，也避免把大段不相干的说明倒进每一次请求。

稳定系统指令通过 OpenAI `Instructions` 或 Anthropic 顶层 `System` 发送，运行时
上下文不会进入消息日志、SQLite 消息表或 TUI transcript。当前进程启动后不会自动
刷新工作目录或 `AGENTS.md` 的变化。

领域模型要点：

- `Session` 持续追加消息；`Turn` 是一次任务轮次；`Step` 是轮次内的一次模型调用
  及其工具执行。
- `Message` 由 `Role` 和有序的 `[]ContentPart` 组成，同一条助手消息可以同时包含
  文本、推理和工具调用。
- `ToolCallPart` 与 `ToolResultPart` 通过 `CallID` 关联，工具结果保留为独立的
  `tool` 角色消息。
- `Message.Source` 记录宿主侧来源（用户、子 Agent、压缩摘要等），不会序列化到
  模型请求中，避免把子 Agent 结果或摘要误当成人类输入。
- 图片通过 `ImagePart.URL` 保存远程 URL 或受限 data URL；PDF 通过
  `DocumentPart` 保存远程 URL 或裸 base64。剪贴板和统一 `read` 工具在进入
  消息前限制原始字节、像素和边长；图片 data URL 和 PDF base64 会随消息
  持久化，并在后续模型请求中重复发送。
- 压缩检查点保存为 `ContextCompaction`，恢复模型可见历史时使用
  `domain.BuildVisibleMessages` 遮蔽被摘要替代的原始消息。

更细的目录归属、持久化边界和编码约定见 [`AGENTS.md`](../AGENTS.md)。

## 上下文管理

`contextmgr` 根据模型窗口和输出上限计算预算，超预算时按以下顺序处理：

1. **裁剪工具结果副本**：超过 `EGENT_TOOL_RESULT_MAX_BYTES` 的单条结果会被截断，
   并成组保留工具调用与结果；原始完整结果仍写入消息日志。
2. **摘要旧历史**：占用仍超过 `EGENT_CONTEXT_TRIGGER_RATIO` 时，保留近期历史
   （`EGENT_CONTEXT_RETAIN_RATIO`），把更早的连续消息交给模型生成摘要。
3. **保存检查点**：摘要保存为 `ContextCompaction`，后续请求用
   `domain.BuildVisibleMessages` 应用最新摘要并跳过被遮蔽的原始消息。

消息日志只追加，压缩不会删除或覆盖旧消息；只有送入模型的副本会被裁剪或替换。

## 可观测性

启用 `EGENT_TRACE_ENABLED=true` 并填好 Langfuse 密钥后，每次顶层轮次会成为一条
trace：

```text
Session
└── Trace = 一次顶层 Turn
    └── agent: main
        ├── chain: step 1 → generation: llm / tool: echo
        └── chain: step 2 → generation: llm
```

`EGENT_TRACE_CAPTURE_CONTENT=false` 时仍上报层级、耗时、模型名、TTFT 和 token
用量，但不写入提示词、模型输出和工具内容。

部署方式、字段映射、内容采集开关和排障细节见
[`docs/observability.md`](observability.md)；项目级调试流程见
[`.agents/skills/egent-langfuse-debugging/SKILL.md`](../.agents/skills/egent-langfuse-debugging/SKILL.md)。

## 作为框架嵌入

`app/` 与 `main.go` 是完整的装配示例。下面的最小程序复用同一套 Runtime、ReAct 循环和内置
工具，只把终端界面换成自己的调用入口（省略了 import 和错误处理辅助函数）：

```go
func main() {
	ctx := context.Background()
	cfg := must(config.Load())

	toolRegistry := must(tools.New())
	newWorker := func(registry *domain.ToolRegistry) (agent.Agent, error) {
		return agent.NewReActAgent(agent.ReActConfig{
			Instruction: "You are a coding agent working inside a terminal.",
			ModelName:   cfg.LLM.Model,
			Model:       must(llm.New()),
			Tools:       registry,
			ContextManager: must(contextmgr.NewManager(contextmgr.Config{
				Model: domain.ModelLimits{
					ContextWindow:   cfg.LLM.ContextWindow,
					MaxOutputTokens: cfg.LLM.MaxTokens,
				},
				TriggerRatio:       cfg.Context.TriggerRatio,
				HeadroomRatio:      cfg.Context.HeadroomRatio,
				RetainRatio:        cfg.Context.RetainRatio,
				ToolResultMaxBytes: cfg.Context.ToolResultMaxBytes,
				SummaryMaxTokens:   cfg.Context.SummaryMaxTokens,
			})),
			MaxTokens: cfg.LLM.MaxTokens,
			Streaming: true,
		})
	}
	worker := must(newWorker(toolRegistry))

	manager := runtime.NewManager()
	if err := manager.RegisterAgent(runtime.AgentRegistration{
		Type:     domain.AgentTypeMain,
		Agent:    worker,
		Tools:    toolRegistry,
		NewAgent: newWorker,
	}); err != nil {
		log.Fatal(err)
	}
	session := must(manager.CreateSession(ctx, runtime.CreateSessionRequest{
		Title:     "demo",
		AgentType: domain.AgentTypeMain,
	}))
	handle := must(manager.StartTurn(ctx, runtime.StartTurnRequest{
		SessionID: session.ID,
		Input: domain.TurnInput{Messages: []domain.Message{{
			Role:  domain.RoleUser,
			Parts: []domain.ContentPart{domain.TextPart{Text: "列出当前目录"}},
		}}},
	}))
	outcome := must(handle.Wait(ctx))
	fmt.Println(outcome.Result.Message)
}
```

`must` 是示例中的通用错误处理辅助函数：
`func must[T any](value T, err error) T { if err != nil { log.Fatal(err) }; return value }`。
几个常用扩展点：

- **更换模型**：实现 `domain.LLM` 的 `Generate` 与 `Stream`，或在 `llm/` 中新增
  提供商适配；领域请求和响应类型保持不变。
- **新增工具**：实现 `domain.Tool` 的 `Definition`、`Execute`、
  `IsConcurrencySafe`，再注册到 `domain.ToolRegistry`。新增工具默认按独占设计，
  有依据并验证后再声明并发安全。需要按会话恢复工具集合时，在
  `runtime.AgentRegistration` 中提供默认 `Tools` 目录和 `NewAgent` 工厂；会话只保存
  工具引用，不保存工具定义或执行依赖。
- **接入观测/限流**：实现 `agent.Middleware`，嵌入 `agent.BaseMiddleware` 后只
  覆盖需要包装的轮次、步骤、模型或工具调用。
- **持久化**：用 `runtime.NewManagerWithRepositories` 传入会话、消息和压缩仓储；
  只给 Runtime 传仓储不会自动补齐 Agent 的持久化依赖。

不配置仓储时 Runtime 完全在内存中运行；需要完整轮次事件时，先调用
`SubscribeSession` 再启动轮次，会话订阅不回放历史。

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

竞态检测需要支持的工具链和 CGO，不要与 `CGO_ENABLED=0` 混用。普通测试使用假模型
和临时数据库，不依赖个人 API Key；包测试通过不等于真实提供商调用或完整应用运行
已验收。

开发规范（目录归属、领域模型约定、持久化边界、Go 注释与交付要求）统一写在
[`AGENTS.md`](../AGENTS.md)，改动前请先阅读。

### 资源占用采样

`scripts/resource-probe.sh` 用 `ps` 采样 egent 进程的常驻内存和 CPU 增量，
结束时输出均值与峰值，不需要改代码或打开端口：

```sh
./scripts/resource-probe.sh                    # 一直采到 ctrl+c
./scripts/resource-probe.sh -d 600 -i 5        # 采 10 分钟，5 秒一次
./scripts/resource-probe.sh -c -o /tmp/egent.csv   # 连 MCP 子进程一起统计并导出 CSV
```

口径与「活动监视器」一致：RSS 是常驻内存；CPU 按两次采样间的累计 CPU 时间
增量计算，单核满载为 100%，多进程合计可以超过 100%。7 路并行的实测数据见
`docs/resource-usage.md`。

### 发布 npm 包

npm 包通过平台子包分发预编译二进制，发布前先做 dry-run：

```sh
export EGENT_NPM_USERCONFIG="$HOME/.npmrc-egent-publish"  # 内含 registry token
./scripts/publish-npm.sh            # 只打包，不写入 registry
./scripts/publish-npm.sh --publish  # 先发平台子包，再发主包
```

发布凭证不写入全局 `~/.npmrc`；`publish-npm.sh` 会把 `--userconfig` 传给所有
npm 命令，缺少登录时直接失败。真实发布成功结束后脚本会删除本轮交叉编译的
平台二进制（`npm/packages/*/bin/`，6 个平台共约 360MB），dry-run 保留产物
便于检查包内容；手工发布或脚本中途失败时需自己执行
`rm -rf npm/packages/*/bin npm/*.tgz`。

## 当前边界

- TUI 启动时不创建会话，首条非空消息才创建并启动首轮；只打开后退出不会产生
  空会话。按 `Tab` 可打开会话切换器并重绘既有 transcript，空会话和子会话不列入
  列表，当前会话只展示不可选。切换的是持久化对话历史，不是 `runtime.ResumeTurn`
  或中断中的执行轮次。
- 会话切换器里的运行状态只来自本进程：另一个 egent 进程正在跑的会话在这里显示
  为空闲。会话占用（`session_leases`）按"进程正在展示"和"轮次正在执行"两种来源
  记账：切到某会话就持有它、切走释放，因此另一个进程打开同一会话时输入框会被
  锁住并显示占用进程号，只能滚动历史、按 `Tab` 切走或按 `Ctrl+G`（也接受 `F5`）重新检查（不后台
  轮询，对方释放后按一下就恢复输入）。占用方进程崩溃后心跳过期，其他进程可以
  接管。
- 系统提示词和运行时上下文里的宿主环境、技能清单在启动时生成；运行中修改
  `AGENTS.md` 不需要刷新（模型每次自己读磁盘），但切换工作目录不会自动重建上下文。
- `runtime.ResumeTurn`、中断轮次恢复和真实审批协议尚未实现，界面不提供审批视图。
- 界面只在灰色运行状态行展示思考：有推理摘要时显示摘要，没有摘要时显示
  原始 reasoning 的最新一行；两者都不进入 transcript。流式正文按事件批次
  直接渲染 Markdown。OpenAI 请求固定携带 `auto` 级推理摘要，Anthropic
  使用原生 thinking 内容。
- 上下文占用来自最近一次模型调用返回的 token 用量；首次调用前显示
  `CTX ░░░░░░░░░░ --`，不根据消息长度另行估算。恢复历史会话后同样先显示
  该占位，直到该会话下一次模型调用返回新的用量。
- 工具输出和 diff 使用固定预览行数，不提供视图展开快捷键；完整工具结果仍写入
  消息日志。工具输出取首 4 行与尾 4 行（失败时各 6 行，合计 12 行），每条源行按
  可用宽度截断而不换行，连续空行折叠成一行，因此一段输出最多占预览行数那么多屏行。
- 界面只保留最近 400 个 transcript 块（约 200 轮），更早的内容不再渲染，滚不到。
  这是纯显示窗口：Runtime、SQLite 和会话切换器读到的历史都是完整的，只是恢复时
  同样只渲染窗口内的最后 400 块。上限来自每帧重建整段 transcript 的成本——不做
  限制时 1000 轮会让单帧渲染涨到约 113 ms。
- 文件 diff 来自工具完成事件的结构化数据，暂不持久化；恢复历史会话或重启后
  无法还原旧 transcript 中的 diff。
- 剪贴板图片和统一 `read` 工具读取的图片都在本地处理为 data URL。单张原图上限 20 MiB，
  最大边 2048 像素、约 256 万像素，编码后上限 10 MiB；需要缩放时会重新编码，
  JPEG 优先使用质量 85，仍超限时降到 80/70/60。data URL 会保存到消息并在
  每次模型请求中重复传输。PDF 上限 10 MiB，以裸 base64 保存到消息；OpenAI
  映射为 `input_file.file_data`，Anthropic 映射为 base64 PDF document。
- `EGENT_WORKDIR` 只是工具的默认工作目录，当前不构成文件系统沙箱。
- npm 发布 macOS、Linux、Windows 的 x64 与 arm64 二进制；`bash` 工具依赖系统
  提供 `bash`，Windows 未安装 Git Bash 或 WSL 时只有该工具不可用，并会返回
  明确提示。
- 子 Agent 是 Runtime 能力，默认装配已注册 `subagent`、父子共用的
  `send_message` 和主 Agent 侧的 `close_subagent` 工具。
- 链路追踪只支持 OTLP/HTTP，不支持 OTLP/gRPC；内容采集开启后，提示词、工具参数
  与结果、模型输出会复制到 Langfuse。
- 技能清单按会话目录扫描一次并缓存，运行中新增或删除技能需要重启；`skill` 工具
  读取的正文本身每次调用都会重新读盘。恢复历史会话时按该会话记录的目录重新发现，
  不保存技能快照。
- `/` 的两处行为不同：**菜单**只在整段输入以 `/` 开头且不含空白时弹出；**展开**
  则扫描每条用户消息里的任意 `/技能名`，包括句子中间。为了让路径不被误认成技能
  引用，`/` 前面是字母、数字或路径字符时跳过，因此 `docs/egolite.md` 不会触发。
- 展开出的技能消息会随本轮输入写入消息日志，正文在那一轮被冻结——之后修改
  `SKILL.md` 不会改动已有历史消息。插话（运行中注入）不触发展开。
- MCP 服务器在后台连接，完成前不能发送消息；加载慢的服务器会把这段等待拉长到
  `startup_timeout_seconds`。之后不自动响应 `tools/list_changed`，修改 `mcp.json`
  需要重启。恢复历史会话时按当前配置解析工具，服务器不存在或工具已移除的引用
  会被跳过。
- 模型调用需要真实 `.env`/环境变量和可用的提供商接口，单元测试不会覆盖真实调用。

## 相关文档

- [`AGENTS.md`](../AGENTS.md)：目录职责、领域模型、持久化与验证约定。
- [`docs/observability.md`](observability.md)：Langfuse 部署、字段映射与排障。
- [`.agents/skills/egent-langfuse-debugging/SKILL.md`](../.agents/skills/egent-langfuse-debugging/SKILL.md)：
  项目级调试流程。
- [`.agents/skills/egent-npm-release/SKILL.md`](../.agents/skills/egent-npm-release/SKILL.md)：
  npm 发布、版本同步、tag 与 GitHub Release 流程。
