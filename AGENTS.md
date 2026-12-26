# egent 开发规范

egent 是以 coding agent 为目标的 Go Agent 框架。核对中文注释、依赖方向、Goose 迁移、无外键、跨包错误哨兵归属与 gofmt 时，需单独验证这些规则。

系统现状看 `docs/architecture.md`，业务术语看 `GLOSSARY.md`，决策原因看 `docs/adr/`。

## 沟通与实施

- 中文沟通；项目说明和开发文档用中文。
- 业务概念一律用 `GLOSSARY.md` 的通用语言：文档、注释和测试名用中文词，Go 标识符用词条括号里的英文。
  新增业务概念先登记词条再写代码，不为同一概念造第二个名字。人和 AI 都用这套词沟通。
- 讨论方案与写代码分开：没确认的方案不当需求实现。
- 新增实现前先 grep 等价能力；行为相同的第二个实现算缺陷，不算扩展。
- 规则能被脚本判定时就写成检查，让它在仓库里自己跑。
  文字只留脚本判不了的判断。模型会声称自己遵守了规则，只有检查能证伪。
- 判断一段代码该不该留：谁在生产、谁在消费、删掉失去什么能力。把同样的复杂度挪到
  别处不算简化；为兼容外部库缺陷而加的兜底属于必要行为。
- 只做当前需求，不提前搭配置框架、插件系统、工作流引擎或多数据库支持。

## 分层

| 层次 | 路径 | 职责 |
| --- | --- | --- |
| 协议服务 | `server/` | 实现 Connect 服务，转换请求、错误与事件，检查客户端持有权 |
| 应用 | `application/` | 编排会话、轮次、目标与协作用例，定义请求、句柄与仓储端口 |
| 领域 | `domain/` | 智能体（Agent）和对话（Conversation）的业务规则和公开值类型 |
| 基础设施 | `infrastructure/` | SQLite 与目录锁、模型提供商、工具、技能发现、工作区、MCP 与观测 |

`kernel/` 是内核进程入口与唯一装配根：装配应用、Agent 与基础设施，构造协议服务并把路由挂到 mux 上（`kernel/protocol.go` 的 `handler`）。`server/` 只实现各 RPC 本身：转换请求、错误与事件，维护客户端持有权；不构造服务和路由。`application.Manager` 只装配六个用例包并管理生命周期，六个用例共用 `application/runtime` 里的 `runtime.State`。应用与领域均不导入协议、服务端或基础设施。`entry/` 放客户端一侧：`entry/client/` 是协议客户端库，`entry/tui/`、`entry/cli/` 是终端入口；协议客户端 `entry/client/`、`entry/tui/`、`entry/cli/` 只依赖 `proto/`、`config`、`pkg`（tui/cli 再依赖 `entry/client/`），不依赖领域、应用、基础设施或 `server/`；分层矩阵与"协议客户端不依赖内核"检查在 `guardrail/layers_test.go`。见 [ADR 0003](docs/adr/0003-kernel-layers.md)、[ADR 0004](docs/adr/0004-consumer-interfaces.md)、[ADR 0010](docs/adr/0010-clients-depend-on-proto-only.md) 和 [ADR 0011](docs/adr/0011-client-and-kernel-directories.md)。

内核只有一个限界上下文，两个核心子域按 [ADR 0007](docs/adr/0007-agent-conversation.md) 单向依赖。`domain/agent/` 负责会话、轮次、协作、完整模型请求、工具与循环规则。`domain/conversation/` 负责消息、模型可见历史、预算、裁剪、压缩和用量锚，禁止反向导入 `domain/agent/`。

子域内部再按战术设计拆成 Go 包，一个子域由多个包组成。智能体：`session`（会话聚合）、`turn`（轮次聚合，包括 `SessionEntry` 读模型与 `TurnInfo.CheckDelegation`）、`loop`（智能体循环）、`collaboration`（协作规则）、`model`（完整请求与重试）、`tool`（工具定义与分批）。对话：`message`（底座）、`history`（追加与可见历史）、`modelcontext`（预算、估算、裁剪、压缩、用量锚）。包之间只能单向依赖，允许的边登记在 `guardrail/domain_test.go`，不引入 `common`、`types` 这类公共杂物包。

应用层按六个用例入口分包：`application/sessions`、`turns`、`goals`、`events`、`collaboration`、`modelcontext`，共享 `application/runtime` 的状态与轮次句柄；根包 `application` 只留 `Manager` 装配与退出。`application/agent/` 管理执行资源、中间件与执行过程中的持久化，调用端口位于 `application/model/` 和 `application/tool/`。用例包之间只向下依赖（`collaboration → turns → {sessions, events, goals}`、`modelcontext → sessions`），目标与轮次互相需要的地方用 `goals.Starter` 端口注入；允许的边登记在 `guardrail/application_test.go`。技能发现与加载位于 `infrastructure/skills/`。

- 目标与清单工具通过应用用例读写。子 Agent 工具位于 `application/collaboration/collaboration.go`，由 `kernel/` 注册。
- 领域层充血：单聚合的读取、规则与写回由领域方法完成，聚合只保留规则、不持有仓储。
  仓储端口（`session.SessionStore`/`GoalStore`、`turn.TurnStore`/`TodoStore`/`PendingInputStore`、
  `history.MessageStore`、`modelcontext.CheckpointStore`）定义在领域包，基础设施实现，
  `kernel` 装配时注入 `session.Sessions`/`session.Goals`、`turn.Turns`/`turn.Todos`/
  `turn.PendingInputs`、`history.Messages`、`modelcontext.Checkpoints`。应用层用领域方法拿聚合
  （`session.Sessions.Load`），再调聚合规则或领域方法。跨聚合的原子写（轮次接受事务）端口留在
  应用层（`turns.TurnAcceptor`）。供应商 SDK 细节留在 `infrastructure/llm/`。

## 领域模型

- 两个主要聚合根都属于智能体。`Session` 管理跨轮次的 `Goal`。`Turn` 管理 `TurnPlan`、`Inbox` 与推理步骤 `Step`。待办状态用 `TodoStatus`。同一次逻辑推理的多次重试仍属同一步骤。
- `Message` 是有序的 `[]ContentPart`：一条助手消息可同时含文本、推理和工具调用，保持分段
  顺序；`ToolCallPart` 与 `ToolResultPart` 按 `CallID` 关联，结果保存为独立 `tool` 消息。
  提供商协议差异在 `infrastructure/llm/` 转换。
- `Message.Source` 是宿主侧来源，不进提供商请求。子 Agent 结果和压缩摘要即使采用 `user`
  角色也不算人类输入；新增来源类型必须有实际消费方。
- 序号各司其职，不互相替代、不用时间戳：`TurnSequence`（会话内轮次）、
  `Message.Sequence`（会话内消息序）、`StepSeq`（轮次内步骤）、事件 `Sequence`
  （轮次事件序）、Hub `DeliverySeq`（投递序）。
- 图片 data URL 与 PDF base64 随消息持久化并在后续请求重复发送；字节、像素、边长和编码
  后体积的限制在进入消息前由 `pkg/imageproc` 与工具完成，不在适配层重做。

## 持久化

- 只有内核进程读写数据库：连接串带 `_txlock=immediate`——先读后写的事务在 WAL 下直接
  `SQLITE_BUSY`，`busy_timeout` 不会等待；`MessageStore.Append` 另外对忙错误按退避整体
  重试。GORM 日志走进程 slog 的 `database.slogLogger`（默认 logger 抓住 `os.Stdout`，
  慢查询会把 TUI 备用屏幕冲成乱码），只记失败和超过 200ms 的查询。
- 一个数据目录同时只允许一个内核进程：`sqlite.Open` 先对数据库目录取操作系统
  文件锁（`infrastructure/instancelock`），取不到就直接失败。客户端发现不到
  内核时用 `client.Connect` 启动 `egent serve`。迁移与中断恢复（把遗留的运行中轮次
  标记为中断）都在开始接受请求前完成。
- 没有会话租约，也没有跨进程接管：单实例之后会话的写入互斥只在协议层判断（客户端
  持有权）。同一会话同一时刻只有一个客户端可发起变更，按 `Egent-Client-Id` 区分客户端
  实例；客户端每 5 秒心跳一次，服务端 20 秒收不到心跳或收到显式断开后交接。持有权只管
  写入，不覆盖执行：客户端断开不影响已接受的轮次。同一会话同时只允许一个运行中轮次，
  由内存名额保证，重复启动返回 `ErrRuntimeSessionBusy`，不排队、不改义成插话。
- 消息日志只追加；压缩检查点单独保存，不删除或覆盖已有消息。创建会话与保存消息是两步，
  保存消息不隐式创建会话，轮次序号用 `NextTurnSequence` 分配。
- 写入责任：会话与目标的读写归 `domain/agent/session/` 的领域方法；轮次终态、清单与待处理输入
  归 `domain/agent/turn/` 的领域方法；消息追加与压缩检查点归 `domain/conversation/` 的领域方法。
  跨聚合的轮次接受事务（轮次序号、轮次记录、未记录输入、目标额度）归应用层的 `TurnAcceptor`。
  执行器只决定这一步要写哪些消息。启用持久化时用例与执行器必须注入同一组仓储。

## 事件与并发

- `agent.EventStream` 是单消费者流。应用层启动轮次后唯一消费并广播；外部
  观察者用 `SubscribeSession`，取结果用 `TurnHandle.Wait`。前端自己组合「确保会话 →
  订阅 → `StartTurn` → 消费到终态 → 关闭订阅」，订阅必须先于启动；应用层不再造会话
  句柄或一次性运行封装。
- 没有订阅者也要跑完轮次；慢订阅者缓冲耗尽时用 `ErrRuntimeSubscriberLagged` 关闭该订阅，
  不阻塞执行主循环。会话订阅不回放历史。
- 工具能否并发由 `IsConcurrencySafe(arguments)` 声明，判定同步且无副作用。相邻的安全调用
  可组成有上限的并行批次，返回给模型的结果保持原调用顺序。`bash` 默认独占，只有参数显式
  `parallel: true` 才进并发批次——shell 命令常有先后依赖；新增工具默认独占。
- 中间件按注册顺序由外向内：`WrapStep` 每步一次并包住该步的模型与工具调用，派生 context
  必须向步骤内传播；`WrapTool` 可能并发执行，共享状态需要同步。
- 模型增量先合并同类 delta：首条立即发，后续按约 40ms 或 256 字节阈值发送，终态前强制
  flush。TUI 按批消费事件，每批只重绘一次。
- 取消用 `CancelTurn`；等待终态要用独立 context，否则已取消的 context 会把终态信息一起
  丢掉。

## 子 Agent

- 只有 `main` 和 `sub` 两层：`subagent` 只注册给主 Agent，子轮次里不能再起子轮次，
  `SessionTree` 只向上取一层父会话。
- 子 Agent 经 `StartSubagent` 建独立会话与轮次，用 `ParentTurnID` 关联。父子共用
  `send_message`：`target` 为 `parent`/`main` 时发给父 Agent，其余按子轮次标识投递；
  应用层发送时不校验父子归属，只校验目标会话未关闭。子 Agent 结束前必须发最终报告。
- 父轮次完成与全部子轮次完成是不同状态，等后代用 `WaitChildren`。父轮次已不在内存
  （用户手动发起或进程重启）时按父会话投递，`ParentTurnID` 只用于溯源。
- 子会话不自动关闭，由模型调 `close_subagent` 回收；`all` 逐个关闭，没有子会话时返回空
  结果。仍有运行中的轮次时默认拒绝（取消会丢掉还没发出的报告），`force` 才先取消。
  关闭只写 `closed_at`，不删只追加的历史。
- `EventTurnStarted` 带本轮新增输入（`TurnInput.NewMessages`）：前端自己提交的输入已回显，
  只按来源挑 `agent`/`subagent` 的建块。四个起轮次入口都汇到 `Turns.StartTurn`。
  `EventInputInjected` 只表示轮次中途投递、被 Agent 消费并写入消息日志的输入。

## 上下文、模型与工具

- 模型窗口与输出硬上限是 `modelcontext.ModelLimits`，按实际模型能力传入；配置只描述策略，新增
  模型不能用裁剪比例冒充能力。
- 模型选择顺序：`EGENT_LLM_MODEL` > `~/.egent/state.json` 选中记录 > `config.json` 遗留的
  `llm.model` > 提供商 `/models` 第一项。选中记录写 `state.json`，不碰用户手写的
  `config.json`，开发模式不读写；`subagent_model` 为空时跟随主 Agent。
- 上下文窗口按「网关上报 > 内置模型表」解析：配了自定义 `llm.base_url` 时启动读一次
  `/v1/models`，取 `context_window`、`context_length` 或 `max_input_tokens`（没有自定义
  地址就跳过，官方接口不返回窗口）；读不到回退到 `config` 的内置模型表，未知模型用
  100 万保守默认。启动日志的 `context_window_source` 记下这次窗口是 `gateway` 还是
  `catalog` 给的，单次输出上限仍是配置里的固定值。
- `/model` 只改进程级选择、**下一轮生效**：不在一轮内跨模型续写推理数据。限制变化时重置
  估算校准倍率，管理器实例不重建。
- 重试只在 `application/agent/` 的模型中间件外层做，最多 3 次总尝试；`infrastructure/llm/` 只负责把临时传输错误、
  408/409/429/5xx 和「正常结束却没有任何正文、工具调用或搜索结果」标记为可重试。
  `max_tokens` 截断不走这条路径；流式响应一旦发布过增量就不再重试；SDK 客户端关闭自动
  重试，避免次数叠加。每次重试前发 `EventModelRetry`，TUI 只在运行状态栏显示。
- 响应提前结束（截断、工具参数无法解析、暂停、未知）时不执行该响应里的工具调用，保留安全
  文本并注入运行时反馈，由模型决定下一步。
- 步数按 `Agent.StepBudgetWarnings` 逐级提醒而非硬停：命中阈值注入一条
  `MessageSourceAgent` 提示，不阻断工具调用；序列末项是本轮硬停点，该步不再提供工具，
  轮次以正常结果收尾。步号由 `domain/agent/loop/` 的循环分配。
- 同名同参的工具调用逐次执行，不计数或注入重复提醒。轮次取消后跳过尚未启动的调用。
- 这三类运行时反馈共用 `application/agent/notice.go` 的构造与投递（持久化、加进本轮上下文、发
  `EventInputInjected`）；触发条件和文案各自维护，不合并成统一的通知调度器。
- 通过 `model.LLMRequest.HistoryRequest()` 生成 `modelcontext.HistoryRequest`，传入非历史部分原始估算 `PromptTokens`、请求指纹 `Envelope`、消息、锚、输出上限和摘要所需信息。完整模型请求与工具定义留在智能体。
- 裁剪只作用于请求副本，保持工具调用与结果成组完整；消息日志保留工具实际返回的内容。
- 压缩有两个入口，摘要逻辑一致、触发条件与保留量不同：`PrepareRequestWithCompaction` 按
  窗口阈值触发（`RetainRatio`），用 Agent 内存里的本轮历史——读取库会丢掉当前轮；触发后
  一次裁到保留水位（`RetainTokens`），不是只裁到刚好低于目标预算，否则上下文会长期贴着
  触发线、每次只腾出几个百分点又要重压；摘要失败时退回只裁到目标预算的确定性投影；
  `CompactSession` 不看阈值，只要还有值得压缩的更早历史就压，保留最近两成
  （`compactRetainRatio`，手动触发就是要腾空间，只压一半往往还得再按一次），
  由应用层从仓储加载后传入。手动压缩若按窗口比例保留，只能
  压动一两组消息，摘要比被替换的历史还长，必然失败。可压部分低于 `compactMinDropTokens`
  （约等于一份摘要的长度）、按比例保留下来只剩最后一条消息，或压缩没有收益
  （摘要不比被替换的历史小、压完仍超预算）时，一律返回 nil、不报错，界面提示
  「没有可压缩的历史」；只有摘要模型调用失败才算失败。
  两者共用 `retentionStart` 与 `persistCompaction`。
- 恢复模型可见历史用 `history.VisibleMessages`（最新摘要 + 全部检查点遮蔽记录），不重复发送
  被摘要替代的原始消息；摘要失败沿用确定性裁剪路径。用量锚只覆盖已持久化的正序号消息，
  未落库消息算进来等于把它们当成免费额度。
- token 估算只统算真的会进入请求的分段：`ReasoningPart` 只按 `ProviderData` 计，思考正文
  （`Content`）两个适配器都不回传，算进去会让推理密集的历史被高估近三成。
- `bash` 是唯一带工具级超时的工具：1 小时上限、默认 3 分钟，`timeout` 参数只能调小。命令
  在独立进程组中启动，取消与超时结束整组，避免 `go test` 这类子树在轮次结束后继续读写
  工作区。超时作为错误工具结果返回模型，不直接终止轮次；不为超时新增接口或外层超时。
- 工具实现 `Definition`/`Execute`/`IsConcurrencySafe`，复用已有的参数解析、路径处理和输出
  限制辅助函数；失败用 `ToolResult.IsError` 表达。相对路径和命令目录按
  `ToolExecutionContext.WorkingDirectory` 解析，缺失或非绝对路径时回退注册根目录。
- 工具在轮次使用前注册完毕，使用期间集合与定义顺序稳定。`tool.ToolRegistry` 没有锁，
  协程不能和同步注册并发写。
- 配置统一走 `config.Load`：当前目录 `.env` 含 `EGENT_` 变量时只读 `.env` 与进程环境变量，
  否则读 `~/.egent/config.json`（缺失则生成模板），未知字段直接报错。新增配置同步
  `config/item.go`、`config/home.go`、加载与校验、`.env.example` 和测试；
  `server` 与核心循环不自己读环境变量。
- 联网搜索用提供商原生工具（OpenAI `web_search`、Anthropic `web_search_20250305`），由
  `EGENT_WEB_SEARCH_ENABLED` 控制并复用模型凭据，不引入第三方 key。结果归一化为
  `message.WebSearchPart` 持久化；回传请求时跳过服务端块，避免跨轮重复搜索。

## 技能与 MCP

- Skills 是提示词层：清单（名称 + 一行说明）注入上下文，正文由 `skill` 工具按需加载，不实现
  技能级权限。客户端用 `pkg/skillmention` 从输入里识别 `/技能名`，以 `InputPart.skill_name`
  提交，正文由 `server` 按会话工作目录展开（`catalog.Expand`），领域层不感知技能；正文上限 8 KB。
  隐式匹配仍走 `skill` 工具。
- 技能根目录是 `~/.agents/skills` 和「仓库根到会话目录」逐层的 `.agents/skills`，按会话
  工作目录解析（会话可在启动目录之外创建），越靠近优先级越高，只扫直接子项。`name`
  必须是小写 kebab-case，`description` 必填；单个文件不合法只告警跳过。
- MCP 配置放独立 `mcp.json`（`EGENT_MCP_CONFIG` 可覆盖）：结构化服务器列表塞不进 `.env`。
  `config.MCPServer` 同时是文件条目和运行配置，先写默认值再解码覆盖，不需要指针字段或
  DTO；超时是全局配置，时长字段统一用 `config.Duration`（JSON 里是秒）。不提供逐服务器
  `env`：stdio 子进程直接继承 egent 的进程环境。`{{VAR}}` 只从进程环境展开，凭证不写进
  `mcp.json`。
- 只支持 stdio 与 streamable HTTP。工具名 `mcp__<server>__<tool>`，超过 64 字符或含非法
  字符时清理并追加稳定哈希，原始名单独保存。MCP 工具默认独占，只有声明 `readOnlyHint`
  才允许并发；`isError` 必须映射为 `ToolResult.IsError`。
- 服务器连不上或列工具失败只告警并跳过，不阻断启动；配置非法才报错。MCP 后台加载、界面
  先启动，加载完成前 TUI 拦截 `submit()`；`startMCPLoad` 必须在所有同步工具注册之后调用。

## 验证与交付

```sh
CGO_ENABLED=0 go test ./...
go vet ./...
go build ./...
gofmt -l .
```

- 行为变更补测试，覆盖正常行为和相关失败路径；模型测试用假模型或本地 HTTP 服务，存储测试
  用临时库，普通测试不依赖个人密钥或开发数据库。
- 并发、事件流、中间件、子 Agent 变化补 `go test -race ./domain/... ./application/... ./infrastructure/tools`（竞态
  检测需要 CGO，不与 `CGO_ENABLED=0` 混用）。
- 持久化变化验证迁移、读写、序号、无外键和重载；压缩变化验证原始消息仍保留、重载后模型
  可见历史正确。
- 终端界面不在执行会话里直接起全屏 TUI：没有终端应答窗口尺寸和 OSC 11 查询时进程会卡住。
  使用独立 PTY 或 tmux 核对布局、配色、输入和退出。

- 交付说明写实际修改、跑过的检查、未验证的边界。包测试通过不等于真实提供商调用、终端
  观感或部署已验收。
- 外部源码研究只以官方仓库的源码、提交记录和 tag 为准，不依赖本机 `node_modules`。
