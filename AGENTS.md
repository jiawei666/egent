# egent 开发规范

本文件适用于整个仓库，是后续开发的默认依据。目标是让开发者和 Agent 能根据
已有约定自行完成实现与验证，减少用户重复交代。用户当前明确要求优先；新增的
长期约定和目录职责变化应同步到本文件，临时讨论、待选方案不写成项目规则。

## 开发方式

- 始终使用中文沟通，项目说明和开发文档使用中文。
- egent 是以 coding agent 为目标的 Go Agent 框架。沿用用户已经确定的架构，
  按当前需求逐步实现；讨论方案与实施代码分开，不把讨论中的建议当成已确认需求。
- 开始修改前先检查 `git status --short`，阅读目标模块、调用方及相邻测试。
  保留用户已有改动，依据当前源码确认实现状态。
- 文件归属、已有 API 的使用和局部实现方式，按本文件及同类代码自行决定。
  只有需求确实缺少关键语义，或需要改变已确定的架构边界时，再向用户说明取舍。
- 优先复用已有类型和流程。新增抽象、依赖或目录应服务当前需求，不提前搭建
  配置框架、插件系统、工作流引擎或多数据库支持。

## 目录与职责

| 路径 | 职责与代码归属 |
| --- | --- |
| `domain/` | 领域模型和接口：会话、消息分段、轮次、事件、收件箱、模型与工具协议、实体仓储接口；保持与具体 SDK、数据库无关。 |
| `agent/` | `Agent` 接口、ReAct 循环、单消费者事件流，以及轮次、步骤、模型、工具四类中间件。 |
| `runtime/` | Agent 注册、会话生命周期、轮次启动和取消、输入注入、子 Agent 编排、会话事件广播。 |
| `contextmgr/` | 模型上下文预算、token 估算、工具结果裁剪、历史投影与摘要压缩。 |
| `llm/` | OpenAI Responses、Anthropic Messages 的请求转换、流式响应及结果归一化；提供商细节留在这里。 |
| `prompts/` | 稳定系统提示词模板、运行时上下文构建和 `AGENTS.md` 加载；只依赖标准库。 |
| `tools/` | 文件、搜索、命令和计划更新等通用编码工具；注册入口为 `registry.go`，各工具按名称分文件。 |
| `ui/tui/` | Bubble Tea 终端界面：transcript、Markdown、工具折叠、文件 diff、composer、运行状态、斜杠命令和会话恢复；只依赖 Runtime/领域接口消费事件。 |
| `config/` | 环境变量加载、默认值和校验；`item.go` 定义配置结构，`config.go` 负责读取，`model_catalog*.go` 维护内置模型窗口。 |
| `observability/` | Langfuse/OTLP trace 导出、Langfuse observation 属性映射和 Agent 观测中间件；依赖 `agent` 和 `domain`，不得被核心执行层反向依赖。 |
| `storage/sqlite/database/` | SQLite 连接、PRAGMA、迁移调用和仓储装配。 |
| `storage/sqlite/migration/` | Goose 迁移执行器；版本化 SQL 放在 `migrations/`，通过 `go:embed` 嵌入。 |
| `storage/sqlite/repository/` | 平铺的实体仓储：`session.go`、`message.go`、`compaction.go`、`asset.go`；存放表映射与读写实现。 |
| `pkg/errors/` | 跨包匹配的哨兵错误，包名为 `apperrors`。 |
| `.env.example` | 可公开的配置模板，与配置加载逻辑同步维护。 |
| `.agents/skills/` | 项目级 Agent Skills；egent 专用流程随仓库维护，不放入全局 skills 目录。 |
| `log/` | 本地运行日志目录；默认追加写入 `log/egent.log`，不纳入版本控制。 |
| `main.go` | 应用启动与依赖装配入口；实现状态见下文。 |
| `cmd/trace-smoke/` | 使用假模型和假工具向真实 Langfuse 发送验收 trace 的独立命令。 |

测试文件放在被测包内，沿用 `*_test.go` 命名。

依赖方向：`domain` 保持独立；`contextmgr` 使用领域模型；`agent` 使用
`domain` 和 `contextmgr`；`runtime` 编排 `agent`。`prompts`、`llm`、`tools`、SQLite
、`observability` 和 `ui/tui` 提供具体实现，通过装配注入。核心执行层通过
领域接口访问模型、工具和仓储，不直接引入提供商 SDK、OTel、GORM 或终端 UI。
依赖 Runtime 的子 Agent 工具放在
`runtime/subagent.go`，避免通用 `tools` 包反向依赖编排层。

## 领域模型与消息

- `Session` 是持续追加消息的会话；`Turn` 是一次 Agent 任务轮次；`Step` 是
  轮次中的一次模型调用及其工具执行。沿用现有命名，不另造同义概念。
- `Message` 使用 `Role` 和有序的 `[]ContentPart`。同一条助手消息可以同时
  包含文本、推理和工具调用；保持分段顺序，不改成单一消息类型或纯文本字段。
- `ToolCallPart` 与 `ToolResultPart` 通过 `CallID` 关联；结果保留为独立的
  `tool` 角色消息。提供商所需的协议差异在 `llm/` 转换。
- `Message.Source` 是宿主侧来源信息，不序列化到模型提供商请求。子 Agent
  结果和压缩摘要即使采用 `user` 角色，也不能当成直接的人类输入。新增来源类型
  必须有实际消费方。
- 图片和文件通过 `AssetID` 引用附件元数据，不把附件二进制写入消息。
  提供商专有的推理数据使用已有 `ReasoningPart.ProviderData` 边界处理。
- 区分各类序号：`TurnSequence` 是会话内轮次序号，`Message.Sequence` 是
  会话内消息顺序，`StepSeq` 是轮次内步骤；事件的 `Sequence` 与 Hub 的
  `DeliverySeq` 分别表示轮次事件顺序和会话投递顺序。消息读取按持久化序号排序，
  不用时间戳替代。

## 持久化与数据库

- 使用 SQLite、GORM 和现有纯 Go SQLite 驱动，保持存储实现不依赖 CGO。
- 所有表都不使用外键，不通过 `FOREIGN KEY`、`REFERENCES` 或
  `ON DELETE CASCADE` 维护依赖关系。对象依赖由应用层显式处理。
- 按实体使用 `SessionRepository`、`MessageRepository`、
  `CompactionRepository`。沿用这些接口，不重新增加泛化的 `History` 聚合层，
  也不为当前单一 SQLite 实现扩展通用存储框架。
- 一个实体表的行映射和读写方法放在同一个仓储文件，方法挂在对应的
  `SessionStore`、`MessageStore` 等结构体上。所有仓储放在同一平铺目录，
  不按表再拆子目录，也不把各表方法集中到一个全局 Store。
- 表结构通过 Goose SQL 迁移维护，不使用 `AutoMigrate` 或仓储内的临时建表
  语句。变更已应用的表结构时新增递增版本的迁移，维护对应的 Up/Down；
  不通过改写历史迁移假装已有数据库会自动更新。
- 会话创建与消息保存是两个步骤。持久化模式先调用 `CreateSession`，保存
  消息不隐式创建会话；轮次序号通过 `NextTurnSequence` 分配。
- 消息日志只追加。`Append` 原子写入一组消息，并返回补齐 ID 和序号后的消息；
  后续处理使用返回值。压缩检查点单独保存，不删除或覆盖已有消息。
- 工具属于代码、配置和运行时注册表，不建立工具数据表。

持久化职责按以下边界维护，避免漏写或重复写入：

| 记录 | 写入责任 |
| --- | --- |
| 会话、轮次序号、本轮新增输入、后续轮次输入 | `runtime/` 通过实体仓储处理。 |
| 模型消息、工具结果、最终助手消息、下一步骤收件箱消息 | `agent/` 的 ReAct 循环处理。 |
| 上下文压缩检查点 | `contextmgr/` 生成，由 `agent/` 写入压缩仓储。 |
| 最终结果的会话内存缓存 | `runtime/` 更新缓存，不再次持久化助手消息。 |

启用持久化时，Runtime 与 ReAct Agent 应注入同一组消息、压缩仓储。
仅给 Runtime 传仓储不会自动补齐 Agent 的持久化依赖。

## 事件、并发与子 Agent

- `agent.EventStream` 是单消费者流。通过 Runtime 启动轮次时，由 Runtime
  唯一消费并广播；外部观察者使用 `SubscribeSession`，等待结果使用
  `TurnHandle.Wait`。直接调用 `Agent.Turn` 时，由调用方负责消费并关闭流。
- 会话订阅只接收订阅后的事件，不回放历史。需要完整轮次事件时先订阅再启动。
  订阅消费与轮次执行并行进行；结束时关闭订阅，读取 `Err()` 判断关闭原因。
  单个轮次结束不代表会话订阅自动结束。
- 没有订阅者也必须完成轮次。慢订阅者缓冲耗尽时，以
  `ErrRuntimeSubscriberLagged` 关闭该订阅，不阻塞执行主循环。
- 工具是否可以并发由 `IsConcurrencySafe(arguments)` 明确声明；判断本身
  必须同步且无副作用。相邻的安全调用可组成有上限的并行批次，独占调用保持顺序，
  返回给模型的结果保持原工具调用顺序。
- 内置读取、搜索、列表工具允许并发，`bash`、`edit`、`write` 和
  `update_plan` 独占执行。
  新增工具默认按独占设计，有依据并验证后再声明并发安全。
- 中间件按注册顺序由外向内包装。`WrapStep` 每次 ReAct 步骤调用一次并包住
  该步骤的模型和工具调用；派生 context 必须向步骤内部传播。`WrapTool` 可能
  并发执行，共享状态需要同步；保持取消、错误和结果沿调用链传播。
- Agent 发布模型增量前合并连续同类型 delta：首条立即发送，后续按约 40ms
  或 256 字节的阈值发送，并在步骤或轮次终态前强制 flush。TUI 按批消费会话
  事件，每个批次只重绘一次，避免慢渲染让订阅者积压。
- 子 Agent 通过 Runtime 创建独立会话和轮次，以 `ParentTurnID` 关联，结果由
  Runtime 回传。保持 `Source` 的真实来源；父轮次完成与全部子轮次完成是不同
  状态，等待后代使用 `WaitChildren`。

## 上下文、模型和工具

- 模型窗口与输出硬上限属于 `domain.ModelLimits`，由调用方按实际模型能力
  提供；上下文配置只描述策略。新增模型时不能用裁剪比例代替模型能力信息。
- 上下文窗口由 `config` 的内置模型表按模型名解析。主流模型族在
  `model_catalog.go` 中校准；其余模型使用 `model_catalog_generated.go` 的
  models.dev 完整快照。查询时先匹配校准模型族和内部路由，再查精确 ID；
  同一 ID 在多个提供商窗口不一致时取较小值。常见网关、厂商和 Bedrock
  路由前缀会逐层去除。未知模型使用 `128000` 保守默认值；单次输出上限固定为
  `8192`，运行时不请求模型目录接口获取窗口。
- 上下文裁剪操作请求副本，保持工具调用与结果成组完整。工具结果写入消息日志
  时保留工具实际返回的内容，模型上下文使用裁剪后的副本；两者不混用。
- 压缩摘要保存为 `ContextCompaction`。恢复模型可见历史时使用
  `domain.BuildVisibleMessages`，应用最新摘要及历史遮蔽记录，不重复发送被
  摘要替代的原始消息。摘要失败沿用既有错误报告和确定性裁剪路径。
- 提供商请求及响应转换集中在 `llm/`，保持 `domain.LLM` 的 `Generate` 与
  `Stream` 语义一致，保留工具调用、停止原因、用量和推理数据的正确映射。
- 工具实现 `Definition`、`Execute`、`IsConcurrencySafe`。复用现有参数解析、
  路径处理、错误结果和输出限制辅助函数。执行失败通过 `ToolResult.IsError`
  明确表达。
- 工具在轮次使用前完成注册，使用期间保持集合与定义顺序稳定，避免数据竞争
  和无谓的提示缓存变化。
- 配置统一由 `config.Load` 读取，进程环境变量优先于 `.env`。新增配置同步
  更新 `config/item.go`、加载与校验逻辑、`.env.example` 及对应测试；
  `domain` 和核心循环不自行读取环境变量。
- 联网搜索使用提供商原生服务端工具：OpenAI Responses 的 `web_search`、
  Anthropic Messages 的 `web_search_20250305`，由 `EGENT_WEB_SEARCH_ENABLED`
  控制并复用模型凭据，不引入第三方搜索 API key。结果归一化为
  `domain.WebSearchPart` 持久化和展示；回传请求时跳过服务端块，避免跨轮
  重复搜索。

## Go 代码规范

- 所有 Go 注释统一使用中文，不保留英文说明。
- 所有包、类型、结构体字段、函数和方法都必须有中文注释，包含未导出声明和
  测试辅助代码；接口方法也需要说明。包说明覆盖每个包，字段注释紧贴字段。
- `//go:embed`、`//go:generate` 等 Go 工具指令必须保持原始写法，不受中文
  注释规则影响。
- 使用清晰、常规的 Go 写法，沿用所在包的命名和组织方式。使用 `gofmt`
  格式化本次修改的 Go 文件。
- 可跨包识别的错误统一放在 `pkg/errors/`，通过 `errors.Is` 匹配，使用
  `%w` 包装底层错误并补充操作上下文，不依赖字符串比较错误。
- 阻塞操作和外部调用传递 `context.Context`。新增 goroutine 要明确其退出条件
  及资源关闭责任，沿用现有锁和通道的所有权边界。

## 常见改动入口

按任务读取对应文件和现有测试，再在上述职责范围内修改：

| 任务 | 需要联动检查的位置 |
| --- | --- |
| 新增或修改普通工具 | `domain/tool.go`、`tools/registry.go`、同类工具文件；验证参数、失败结果、副作用与并发声明。 |
| 新增模型提供商 | `domain/llm.go`、`llm/factory.go`、现有适配器、配置和环境模板；验证请求转换、流式与非流式响应。 |
| 修改消息分段或来源 | `domain/part.go`、`domain/message.go`、仓储 JSON 编解码、两个 LLM 适配器，以及上下文处理。 |
| 新增持久化字段或实体 | 领域类型、对应仓储文件、SQL 迁移、`database.Database` 装配；需要核心层访问时沿用实体接口。 |
| 修改 ReAct 或中间件 | `agent/react.go`、`agent/middleware.go`、`agent/agent_test.go`、`agent/parallel_test.go`。 |
| 修改链路追踪 | `observability/`、`config/` 的 `Observability`、`.env.example`、`cmd/trace-smoke/`、`docs/observability.md`；验证 span 层级、内容开关、OTLP 认证头和关闭刷新。 |
| 更新内置模型窗口 | `config/model_catalog.go`、`config/model_catalog_generated.go`、`config/llm_test.go`；生成数据时从 models.dev 快照运行 `go run config/internal/cataloggen/main.go`，并复核主流模型校准覆盖。 |
| 修改事件或轮次生命周期 | `domain/turn_event.go`、`agent/stream.go`、`runtime/turn.go`、`runtime/event_hub.go` 及其测试。 |
| 修改子 Agent 或消息注入 | `domain/inbox.go`、`runtime/subagent.go`、`runtime/interject.go`、`runtime/subagent_test.go`。 |
| 修改压缩或历史恢复 | `contextmgr/`、`domain/message_surface.go`、`storage/sqlite/repository/compaction.go`、`runtime/persistence_sqlite_test.go`。 |
| 修改终端交互或渲染 | `ui/tui/`、`domain/turn_event.go`、`domain/tool.go`、`runtime/event_hub.go`；验证流式 Markdown、灰色运行状态、斜杠菜单、会话恢复、工具长输出、文件 diff 和窄屏布局。 |
| 修改系统提示词或运行时上下文 | `prompts/`、`agent/react.go`、`llm/openai.go`、`llm/anthropic.go`、`contextmgr/estimate.go`、`main.go`；验证 system/user 分流、AGENTS.md 顺序和 token 预算。 |
| 修改计划工具或 TUI 计划展示 | `domain/plan.go`、`tools/update_plan.go`、`ui/tui/model.go`、`ui/tui/plan.go`；计划更新仍使用普通工具事件，不新增事件类型。 |

## 验证与交付

- 先运行受影响包的测试。业务行为变更补充有意义的测试，覆盖正常行为和相关
  失败路径；纯文档修改检查内容、引用路径和差异，不为文字编写形式化测试。
- 模型调用测试优先使用现有假模型或本地 HTTP 测试服务；存储测试使用临时或
  内存数据库。普通测试不依赖个人 API 密钥或实际开发数据库。
- 并发、事件流、中间件或子 Agent 行为变化时，补跑受影响包的竞态检查，例如
  `go test -race ./agent ./runtime ./tools`。竞态检测需要支持的工具链和 CGO，
  不与 `CGO_ENABLED=0` 混用。
- 持久化变化需验证迁移、读写、序号、无外键约束和重载；压缩变化需验证原始
  消息仍保留，重载后的模型可见历史正确。
- 最后执行 `git diff --check`，核对修改范围。交付说明实际修改、已运行的检查
  及未验证的边界；包测试通过不等于真实提供商调用或完整应用运行已验收。

当前验证命令：

```sh
CGO_ENABLED=0 go test ./...
go vet ./...
go build ./...
go build -o /tmp/egent-trace-smoke ./cmd/trace-smoke
```

## 当前实现边界

以下是需要核对的现状，不是永久限制；相关能力完成后同步更新本节。

- Go 版本、工具链及依赖以 `go.mod` 为准，沿用项目工具链，不为解决局部问题
  修改系统 Go 环境或批量升级依赖。
- `main.go` 已装配配置、SQLite、模型、工具、上下文管理、Runtime、观测和
  TUI；`go run .` 仍需要真实 `.env`/环境变量以及可用的模型接口，不能把包级
  测试通过当成真实模型调用已验收。
- 联网搜索依赖提供商原生服务端工具；OpenAI 兼容网关和 Anthropic 兼容端点
  需实际支持对应工具。OpenAI 只归一化来源 URL，Anthropic 保留标题、URL 和
  页面时间，暂不解析每条结果的正文摘要；真实提供商的搜索调用尚未在本机
  验收。
- TUI 启动时不创建会话，首条非空消息到达后才创建会话、建立订阅并启动首轮；
  只打开后退出不会产生空会话。`/resume` 通过会话仓储列出最近会话，再由
  Runtime 读取原始消息并重绘 transcript，空会话和当前会话不进入选择器。恢复
  的是持久化对话历史，不是 `runtime.ResumeTurn`；中断轮次恢复和真实审批协议
  仍未实现，第一版不伪造审批界面。
- TUI 只在输入框上方“运行中 + 耗时”的状态行展示思考：有 reasoning summary
  时显示摘要，没有摘要时回退到原始 reasoning 的最新一行；两者都不进入
  transcript。流式正文按会话事件批次直接渲染 Markdown；工具输出和 diff 使用
  固定预览行数，不提供视图展开快捷键，完整工具结果仍写入消息日志。
  OpenAI 请求固定携带 `auto` 级推理摘要，不提供配置开关；Anthropic 使用原生
  thinking 内容。
- 底部输入组件使用无底色圆角输入卡片，最多显示 10 行；超出时首行显示 `...`，
  底部保留最新内容。模型、session 和快捷键信息显示在卡片下方并与输入内容
  同宽对齐，不放进输入框边框内部。下一行左侧显示工作目录，右侧显示最近一次
  模型调用报告的上下文占用百分比和 token 数；窄终端优先保留百分比，首次
  模型调用前显示 `上下文 --`。状态行、输入卡片和底部信息作为 transcript 尾部
  随历史一起滚动，向上查看时全部隐藏，不固定在终端底部。在历史位置开始输入、
  历史回填、发送和排队会回到底部；处于底部时继续跟随新输出。`Home` / `End`
  跳到 transcript 顶部 / 底部，`PgUp` / `PgDn` 和滚轮用于逐步滚动。
  状态行与输入卡片作为一组，和上方对话之间保留一行空白；状态行紧贴输入卡片。
  轮次运行中显示动态耗时，成功完成后在同一位置保留本轮总耗时，直到下一轮开始。
  视口高度按终端高度固定，历史增长和会话恢复只增加视口内部滚动内容。输入 `/`
  打开斜杠命令菜单，上下键选择、`Tab` 补全当前命令、回车确认；当前只有
  `/resume`，确认命令后再选择历史会话并恢复。恢复后会清空本地输入历史和
  上下文用量显示，直到下一次模型调用返回新的 token 用量。
- 文件 diff 来自工具完成事件中的结构化 `ToolResult.FileChanges`，在工具完成后
  一次性显示，不解析流式工具参数；新增和删除行使用整行红绿底纹，不展示
  `@@` hunk 头。该观察数据目前不随工具结果消息持久化，重启后不能从旧
  transcript 还原 diff；恢复历史会话也不会还原旧 diff。
- Langfuse 接入已经具备独立 `observability` 包、配置、Step 中间件和 smoke
  命令，并已在本机 Langfuse 4.88.0 验证真实 OTLP 入库、层级、完整 prompt、
  工具输入输出、token 用量、耗时和 TTFT；根 `main.go` 已按配置接入，异步
  子 Agent 的实际 waterfall 展示仍需在完整 Runtime 场景下验收。
- ReAct 的系统指令来自 `ReActConfig.Instruction`，运行时上下文来自
  `ReActConfig.RuntimeContext`。后者作为独立 `user` 请求消息发送，不进入消息
  日志；当前 Runtime 仍不会自动把 `Session.InitialInstruction` 注入 Agent，
  装配时需要显式设置。
- `prompts` 在启动时从仓库根目录到当前工作目录收集 `AGENTS.md`，总量限制约
  32 KiB，并根据工具注册情况决定系统提示词是否包含 `update_plan` 说明。
  当前进程启动后不会自动刷新工作目录或已加载的 `AGENTS.md`。
- `update_plan` 是普通独占工具，只校验计划并返回 `Plan updated`。TUI 从现有的
  `ToolStarted` / `ToolCompleted` 事件中读取工具参数，原地更新当前轮次的计划块；
  没有新增事件类型、计划表或独立持久化状态。
- `runtime.ResumeTurn` 尚未实现；压缩检查点恢复历史不等于恢复中断的执行轮次。
- 图片和文件已有领域引用及元数据存储，但 LLM 适配器尚无附件内容解析链路，
  不能据此宣称支持完整的多模态请求。
- `EGENT_WORKDIR` 是工具的默认工作目录，当前路径处理不构成文件系统沙箱；
  `bash` 工具依赖宿主机可用的 `bash`。

## 外部源码研究

研究 DeepSeek Harness 时，只以官方 GitHub 仓库的源码、提交记录和发布 tag
为准。不要解包或依赖本机 App 内的 `node_modules`；需要运行时先确认要核对的
版本，再通过 GitHub 页面、raw 文件、API 或官方仓库的浅克隆读取对应源码，
并注明仓库和 commit/tag。
