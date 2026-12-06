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
- 动手写新实现前先搜已有实现，顺序是：`grep` 待新增的符号或等价能力（例如
  `Hardwrap`、`wrapPlain`），读匹配确认真实调用方、所属包和生效路径，再判断
  要不要新增。已有能力够用就复用；确有必要新增时，能说清它和已有实现的差别。
  行为相同的第二个实现属于缺陷，不属于扩展。
- 判断一段代码该不该留：先问谁在生产、谁在消费、删掉会失去什么能力。只是把
  同样的复杂度挪到别处不算简化；为兼容外部库缺陷而加的兜底属于必要行为，
  不是冗余。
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
| `skills/` | Agent Skills 发现、`SKILL.md` frontmatter 解析、技能清单渲染和 `skill` 工具；只依赖标准库和 `domain`。 |
| `mcp/` | MCP 客户端：stdio 与 streamable HTTP 连接、工具命名、结果投影和连接关闭。 |
| `tools/` | 文件、搜索和命令等通用编码工具；注册入口为 `registry.go`，各工具按名称分文件。 |
| `ui/tui/` | Bubble Tea 终端界面：transcript、Markdown、工具折叠、文件 diff、composer、运行状态、斜杠命令、`/` 技能选择、主动压缩、`Tab` 会话切换器（含子代理会话）和退出告别页；状态行与输入卡片固定在视口下方，不随历史滚动；只依赖 Runtime/领域接口消费事件，另可读取 `skills` 的只读清单。界面只保留 `maxTranscriptBlocks` 个显示块，超出部分不渲染。 |
| `config/` | 配置加载、默认值和校验；`item.go` 定义配置结构，`config.go` 负责合并环境变量、`.env` 与用户配置，`home.go` 负责 `~/.egent/config.json` 的定位、模板和解析，`model_catalog*.go` 维护内置模型窗口。 |
| `observability/` | Langfuse/OTLP trace 导出、Langfuse observation 属性映射和 Agent 观测中间件；依赖 `agent` 和 `domain`，不得被核心执行层反向依赖。 |
| `storage/sqlite/database/` | SQLite 连接、PRAGMA、迁移调用和仓储装配。 |
| `storage/sqlite/migration/` | Goose 迁移执行器；版本化 SQL 放在 `migrations/`，通过 `go:embed` 嵌入。 |
| `storage/sqlite/repository/` | 平铺的实体仓储：`session.go`、`message.go`、`compaction.go`、`session_lease.go`；存放表映射与读写实现。 |
| `pkg/errors/` | 跨包匹配的哨兵错误，包名为 `apperrors`。 |
| `pkg/imageproc/` | 图片解码、尺寸预算、缩放和 data URL 编码；供 TUI 与工具共用。 |
| `pkg/workspace/` | 仓库根目录定位与「根目录到当前目录」的逐层展开；供 `prompts` 与 `skills` 共用。 |
| `.env.example` | 可公开的配置模板，与配置加载逻辑同步维护。 |
| `.agents/skills/` | 项目级 Agent Skills；egent 专用流程随仓库维护，不放入全局 skills 目录。 |
| `log/` | 本地联调日志目录；默认日志写入 `~/.egent/log/egent.log`，该目录不纳入版本控制。 |
| `app/` | 启动装配：日志、数据库、模型、提示词、技能、上下文、MCP、观测和 Runtime 注册；供 TUI 与无头入口共用，不含业务逻辑。 |
| `main.go` | 入口：进程生命周期（信号、取消）、一次性命令的错误到退出码映射、用 `app` 装配依赖并启动 TUI；`-ldflags -X main.version` 在这里注入版本号，再传给 `cli.Run`。 |
| `cli/` | 命令行：子命令分发、`-p/--print` 的选项解析与一次性执行、`config init`、帮助与版本输出；`Run` 返回「是否已处理」和错误，退出码由 `main.go` 决定（0 完成、1 失败、2 用法错误、130 被中断）。选项解析统一用标准库 `flag`，`-p` 是布尔开关、提示词走位置参数，不手写取值扫描。 |
| `ui/headless/` | 无头单轮运行入口：复用 `app` 装配，正文写标准输出、过程写标准错误，结束时在标准错误输出 `session <id> turn <n> <status>`；没有 `main` 函数，由 `main.go` 的 `-p/--print` 与同目录测试用例启动。 |
| `eval/` | 本地评测：`run.sh` 为每题准备隔离工作区（干净进程环境、独立 HOME、独立 `EGENT_WORKDIR` 与 SQLite）跑一次无头轮次，再用题目自带的 `check.sh` 判定；任务是自包含的小回归集，不依赖网络和本机状态。 |
| `npm/` | npm 主包 `@jiawei666/egent`、启动器 `bin/egent.js` 和 `packages/` 下的平台子包；子包只存放构建产物，不提交二进制。 |
| `scripts/` | `build-npm.sh` 交叉编译 macOS/Linux/Windows 的 x64 与 arm64 二进制并同步版本，`publish-npm.sh` 按“先平台子包、后主包”的顺序发布，真实发布成功后删除本轮构建产物；`resource-probe.sh` 采样 egent 进程的 RSS 与 CPU 增量，用于评估多进程长任务的资源占用。 |

测试文件放在被测包内，沿用 `*_test.go` 命名。

依赖方向：`domain` 保持独立；`contextmgr` 使用领域模型；`agent` 使用
`domain` 和 `contextmgr`；`runtime` 编排 `agent`。`prompts`、`skills`、`mcp`、`llm`、`tools`、SQLite
、`observability` 和 `ui/tui` 提供具体实现，由 `app/` 装配注入；`ui/headless`
只依赖 `app`、`config`、`domain` 和 `runtime`。核心执行层通过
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
- 图片通过 `ImagePart.URL` 保存远程 URL 或受限 data URL；PDF 通过
  `DocumentPart` 保存远程 URL 或裸 base64。剪贴板和统一 `read` 工具在进入消息前
  限制原始字节、像素、边长和编码后字节，不在模型适配层重复处理。图片 data URL
  和 PDF base64 会随消息持久化，并在后续请求中重复发送。
  提供商专有的推理数据使用已有 `ReasoningPart.ProviderData` 边界处理。
- 区分各类序号：`TurnSequence` 是会话内轮次序号，`Message.Sequence` 是
  会话内消息顺序，`StepSeq` 是轮次内步骤；事件的 `Sequence` 与 Hub 的
  `DeliverySeq` 分别表示轮次事件顺序和会话投递顺序。消息读取按持久化序号排序，
  不用时间戳替代。

## 持久化与数据库

- 使用 SQLite、GORM 和现有纯 Go SQLite 驱动，保持存储实现不依赖 CGO。
- GORM 跑自己的 `database.slogLogger`，把 SQL 日志写进进程 slog（也就是
  `egent.log`），不使用 GORM 默认 logger：它包初始化时就把 `os.Stdout` 抓在手里，
  `app` 里的 `log.SetOutput` 改不动它，TUI 占着备用屏幕时一条慢查询日志会直接
  写进终端，把输入卡片冲成乱码。只记失败的 SQL 和超过 200ms 的慢查询，
  `gorm.ErrRecordNotFound` 不进日志。
- SQLite 连接带 `_txlock=immediate` 打开，事务在 `BEGIN` 时取写锁。多个 egent
  进程可能共用同一个数据库，而先读后写的事务在 WAL 下会直接得到
  `SQLITE_BUSY`，`busy_timeout` 不会等待；`MessageStore.Append` 另外对忙错误
  按退避整体重试，避免一次瞬时锁冲突让整条轮次失败。
- 所有表都不使用外键，不通过 `FOREIGN KEY`、`REFERENCES` 或
  `ON DELETE CASCADE` 维护依赖关系。对象依赖由应用层显式处理。
- 跨进程协调使用 `session_leases` 表：进程启动轮次前取得会话占用，TUI 打开或
  切换到某个会话时也通过 `HoldSession` 持有它，两者共用同一条租约；每 5 秒刷新
  心跳，20 秒没有心跳视为持有者已退出，可被其他进程接管。占用不限制其他进程
  读取历史：TUI 打开被占用的会话时封住输入框并显示占用进程号，只保留滚动、
  切会话、退出和 `Ctrl+G`（兼容 `F5`）主动重新检查，不做后台轮询。跨进程识别
  统一走 `SessionLeaseRepository`，不引入文件锁或额外的 daemon。
- 占用是**进程级**的：碰过就持有，轮到进程退出才放手。展示过的会话即使切走、
  不再显示、轮次已经结束，本进程仍持有它，不提供「切走即释放」的入口（没有
  `ReleaseSession`），因为切个会话就被别的终端抢走不符合直觉。代价是另一个
  进程在这些会话上会看到占用提示，直到持有进程退出；多进程并行请分用不同会话。
- 占用表只按会话记账，不记录轮次：同一会话在进程内只允许一个轮次，由
  `Manager` 的内存名额保证，重复启动返回 `ErrRuntimeSessionBusy`。删除只在
  `Manager.Shutdown` 里**同步**完成，不交给心跳协程在退出时补做：进程退出时
  数据库可能已经关闭，异步释放会失败并把占用留在表里，其他进程只能等心跳过期
  才能接管。
- 按实体使用 `SessionRepository`、`MessageRepository`、
  `CompactionRepository`、`SessionLeaseRepository`。沿用这些接口，不重新增加泛化的 `History` 聚合层，
  也不为当前单一 SQLite 实现扩展通用存储框架。
- 一个实体表的行映射和读写方法放在同一个仓储文件，方法挂在对应的
  `SessionStore`、`MessageStore` 等结构体上。所有仓储放在同一平铺目录，
  不按表再拆子目录，也不把各表方法集中到一个全局 Store。
- 表结构通过 Goose SQL 迁移维护，不使用 `AutoMigrate` 或仓储内的临时建表
  语句。变更已应用的表结构时新增递增版本的迁移，维护对应的 Up/Down；
  不通过改写历史迁移假装已有数据库会自动更新。
- 会话创建与消息保存是两个步骤。持久化模式先调用 `CreateSession`，保存
  消息不隐式创建会话；创建时必须提供 Agent 类型，轮次序号通过
  `NextTurnSequence` 分配。
- 会话 Agent 只有 `main` 和 `sub` 两种类型，持久化字段为 `agent_type`。
  Runtime 注册表按 `domain.AgentType` 建键；执行身份由会话类型传入
  `TurnInput`、`TurnContext`、工具上下文和观测层，不保留 Agent 实例名称。
- 新建会话只由调用方提供 Agent 类型，工具快照从该类型的注册项生成；调用方不
  直接传工具列表。持久化会话恢复时只使用已保存的 Agent 类型和工具快照；绑定
  缺失应直接报错，不能回退到调用方传入的类型或默认 Agent。
- 消息日志只追加。`Append` 原子写入一组消息，并返回补齐 ID 和序号后的消息；
  后续处理使用返回值。压缩检查点单独保存，不删除或覆盖已有消息。
- 工具实现属于代码和运行时注册表，不建立工具表。会话只保存 Agent 类型、工具
  名称、工具种类和顺序；恢复时由 Runtime 从当前工具目录解析，目录中不存在的
  工具跳过。`web_search` 等提供商系统工具仍由当前配置决定，不进入会话工具引用。

持久化职责按以下边界维护，避免漏写或重复写入：

| 记录 | 写入责任 |
| --- | --- |
| 会话、Agent 与工具引用、轮次序号、本轮新增输入、后续轮次输入 | `runtime/` 通过实体仓储处理。 |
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
- 前端发起轮次统一走 `Manager.StartTurn`，`runtime` 不提供会话句柄或一次性运行
  封装：前端自己组合「确保会话存在 → 订阅 → `StartTurn` → 消费到终态 → 关闭
  订阅」，订阅必须在启动轮次之前建立。`ui/tui` 和 `ui/headless` 各自组合这段顺序，
  新增前端照此实现，不要在 `runtime` 再造同义封装。取消时用 `CancelTurn` 结束
  运行中的轮次，等待终态要用独立上下文，避免已取消的上下文把终态信息一起丢掉。
- 没有订阅者也必须完成轮次。慢订阅者缓冲耗尽时，以
  `ErrRuntimeSubscriberLagged` 关闭该订阅，不阻塞执行主循环。
- 工具是否可以并发由 `IsConcurrencySafe(arguments)` 明确声明；判断本身
  必须同步且无副作用。相邻的安全调用可组成有上限的并行批次，独占调用保持顺序，
  返回给模型的结果保持原工具调用顺序。
- 内置读取、搜索、列表工具允许并发，`edit`、`write` 独占执行；`bash` 默认独占，
  只有调用方在参数里显式声明 `parallel: true` 时才进入并发批次——shell 命令之间
  常有先后依赖（`git add` 与 `commit`、`mkdir` 与 `cp`、install 与 test），不能
  默认假定独立。`IsConcurrencySafe` 只读参数，判定同步且无副作用。
  新增工具默认按独占设计，有依据并验证后再声明并发安全。
- 中间件按注册顺序由外向内包装。`WrapStep` 每次 ReAct 步骤调用一次并包住
  该步骤的模型和工具调用；派生 context 必须向步骤内部传播。`WrapTool` 可能
  并发执行，共享状态需要同步；保持取消、错误和结果沿调用链传播。
- Agent 发布模型增量前合并连续同类型 delta：首条立即发送，后续按约 40ms
  或 256 字节的阈值发送，并在步骤或轮次终态前强制 flush。TUI 按批消费会话
  事件，每个批次只重绘一次，避免慢渲染让订阅者积压。
- 同一会话在同一进程内只允许一个轮次：`StartTurn` 拿不到名额（已有启动中的
  轮次或运行中的轮次，由内存名额 `sessionStarts` 与 `turnHandles` 判断）时直接
  返回 `ErrRuntimeSessionBusy`，不排队、不改义成插话，由调用方提示；Agent 在写出
  收尾正文、即将结束轮次前会再检查一次收件箱，模型生成期间到达的插话因此不会丢。
- 当前架构只有 `main` 和 `sub` 两层 Agent。`subagent` 工具只注册给主 Agent，
  子 Agent 不能再创建子 Agent；Runtime 的 `StartSubagent` 会拒绝在子轮次里
  继续启动子轮次，不要为子 Agent 增加委托入口或嵌套能力。`SessionTree` 只
  向上取一层父会话，不支持多层嵌套。
- 子 Agent 通过 Runtime 创建独立会话和轮次，以 `ParentTurnID` 关联。Runtime
  不再自动回传子轮次终态；父子 Agent 共用 `send_message`：`target` 为
  `parent`/`main` 时发给父 Agent，其余值按子轮次标识投递。Runtime 不校验
  调用方与目标的父子归属，只校验目标会话未关闭。指向父 Agent 时按会话投递，
  不要求发送方轮次带 `ParentTurnID`：父轮次仍在内存时沿用原轮次，父轮次
  已不存在（用户在子会话手动发起轮次或进程重启）时按父会话投递，父轮次
  标识从子会话消息的 `Source.ParentTurnID` 恢复后仅用于溯源。子 Agent
  必须在结束前用 `send_message` 发送最终报告。保持 `Source` 的真实来源；父轮次完成与全部子轮次完成是不同
  状态，等待后代使用 `WaitChildren`。
- `EventTurnStarted` 带本轮新增输入（`TurnEvent.NewMessages`，由 `TurnInput.NewMessages`
  原样搬来）：前端自己提交的输入在提交时已经回显，只按来源挑出自己没参与的那
  部分（`agent`/`subagent`）建块。新增起轮次路径不必自己广播输入：四个入口
  （`StartTurn`、`StartSubagent`、`dispatchToSession`、`startFollowupWithMessages`）
  都汇到 `startTurn`，输入跟着轮次身份一起到达，不会出现“消息已在库里却要等下一次
  从仓储重建才看得见”。`EventInputInjected` 只表示轮次中途投递到收件箱、
  被 Agent 消费并写入消息日志的输入，与轮次开始时的输入分工按时间位置划分。
- `close_subagent` 只由主 Agent 使用，用于关闭子会话。`child_turn_id` 接受子轮次
  标识、子会话标识或 `all`；`all` 逐个关闭调用方会话下仍未关闭的子会话，没有
  子会话时返回空结果。按子会话标识关闭是为了让进程重启后仍能回收：重启后轮次
  句柄已经不在内存，只认轮次标识会让模型永远关不掉老子会话。子会话仍有运行中
  的轮次时默认拒绝关闭（取消会丢掉还没用 `send_message` 发出的最终报告），
  `force` 为 true 才取消后再关闭。关闭只写入会话的 `closed_at`，不删除只追加的
  消息历史。`list_subagents` 只读列出调用方会话下仍未关闭的子会话（会话标识、
  最近轮次状态），会话清单来自 `SessionTree`，因此重启后依然可见。
- 子会话不会在轮次结束后自动关闭，回收由模型自己调用 `close_subagent` 发起。
- 子代理会话不再有独立的斜杠命令入口：`Tab` 切换器同时承担这份清单，子会话
  缩进一层挂在所属主会话下面（`└` 分支），父会话不在本次加载范围内时退回顶层，
  从子会话打开也能在主会话那一行切回去。斜杠菜单只保留系统命令、`/model` 和
  技能，不再提供会话列表。
- 会话切换器由 `Tab` 唤出，`Tab` 或 `Esc` 关闭。`Tab` 只做两件事：斜杠菜单
  可见时补全命令，其余情况开关切换器；它不发送也不排队草稿。列表按
  `WorkingDir` 分组、按更新时间倒序，当前会话只展示不可选，但要和别的会话
  有明显区别：标题与 `current` 标记走强调色（不再整行压暗，压暗会让人第一眼
  找不到自己在哪个会话）。运行中的会话（含当前会话）用和工具行同一套呼吸
  动画的小圆点 `•` 标记（和工具行同一字形），面板高度随终端高度增长。
  切换不中断原会话的轮次，界面沿用列表里的轮次状态以便直接取消或排队。
  列表第一行固定是「新建会话」：选中后输入会话目录（默认当前目录，`Tab` 按目录
  补全并补上尾部斜杠，`Esc` 退回列表并恢复原草稿），目录输入复用输入框但换成
  强调色下划线并加「工作目录」标签，确认后按该目录开始一个空会话，仍沿用懒创建。`Delete` 关闭选中会话，只写 `closed_at` 并停止它在本进程的轮次，关闭后不再
  出现在列表里，只能查看历史；结果只以面板内约 2 秒的临时提示表达，不写
  transcript；`Esc` 在斜杠菜单和会话列表里直接收起整层，不
  退回上一层菜单。
- 布局固定分层：视口只放 transcript（欢迎页 + 显示块），状态行、`[steer]` 提示、输入卡片和帮助面板
  固定在视口下方，不随历史滚动；帮助面板贴在输入卡片上方，和会话切换器、斜杠菜单同一层。
  整帧行数只由 `frameView` 一处决定：先渲染固定栏（`chromeLayout`），视口拿走剩下的行数，
  两份相加必然等于终端高度，不再事后「超了裁顶、少了补底」。历史不足一屏时多出来的空行
  留在视口内部，固定栏仍贴着屏幕底部——空行补在固定栏下方会让整帧以换行结尾，终端随之上滚
  一行，渲染器下一帧的行号就和屏幕错位，残影正是这么来的。整帧出口还要过一遍
  `sanitizeFrameLines`：行内的控制字符必须清掉、制表符按制表位展开、每行裁到终端宽度内。
  换页符 `\f` 与垂直制表 `\v` 在终端里等同换行，`\r` 把光标拉回行首，`\t` 推到下一个
  制表位，任何一处都会让一行占掉两行、整帧顶出屏幕，而渲染器认为底部那几行没变、再也不重画，
  于是固定栏残缺到重启为止；工具结果（`pdftotext` 之类）天然带这些字符，不能指望上游干净。视口高度会随状态行出现/消失变化，
  因此「是否跟随底部」必须用改动前的几何判断。`refreshViewport` 用
  `contentSignature`（宽度 + 累计追加块数 + 各块 `revision` 之和）指纹决定要不要重建
  transcript：心跳、状态行动画和滚动都不重建，只有块内容、宽度变化或追加块才重建。
  累计追加块数只增不减，不能用当前块数代替：块数会停在上限，追加与丢弃在同一帧里
  互相抵消，指纹不变会把新块吞掉（刚确认的插话要等下一次 revision 变化才出现）。
  鼠标文本选择按
  「transcript 后接固定栏」的统一行号记录，拖动可以跨到输入卡片，滚动时 transcript 部分仍跟着文字走。
  欢迎页的快捷键方框按内容自然宽度（`welcomeShortcutContentWidth` + 边框内边距）渲染并整体
  居中，不铺满输入卡片：说明文字本来不多，撑满整行会让欢迎页又空又偏；放不下时退回居中
  的单行提示，不截断边框。
- 输入框只把 Enter 当提交，换行走 Shift+Enter / Alt+Enter：`ui/tui/input.go` 把终端发来的
  `ESC+CR`（Alt+Enter）和 CSI-u / modifyOtherKeys 里的 Shift+Enter 改写成「粘贴一个换行」，
  否则 Bubble Tea v1 会把 `ESC+CR` 拆成 esc 和 enter，等于先取消轮次再提交草稿；ctrl+j 不绑换行，
  因为有的终端把 Enter 发成 LF。
- 粘贴不能变成「每行一条消息」。终端把一次粘贴写进来时会拆成好几段，段与段之间就是换行，
  而 `\r` 在终端里就是 Enter：一个换行触发一次提交，一条多行文本就被拆成好几条消息。
  统一由 `deferSubmit` 兜住——Enter 的提交延后 `submitDelay` 再触发，期间只要有文字进来，
  这个 Enter 就落成换行（并在 `pasteStreamWindow` 内继续按粘贴处理，因为分段粘贴常以单独
  一个换行收尾），整段文本留在输入框里等用户自己发送。真人打字后的 Enter 前面没有紧跟的
  粘贴，仍然立刻发送。延迟必须由 `tea.Tick` 给出，不要同步 sleep，也不要在输入层再写一套
  「猜这是不是粘贴」的分支：同一件事只留一个实现。
- 退出终端有两条路径：`ctrl+c` 在输入框有草稿（含已附加图片）时只清空草稿；
  草稿为空时第一次按下只进入待确认状态并在输入卡片上方显示提示，`3` 秒内再按
  一次才结束进程，期间按其他键即取消待确认；`/exit` 命令直接退出。两者在轮次
  运行中同样可用，收尾路径也完全一致。
- 两条退出路径都走 `model.close()`，由 `Manager.Shutdown` 统一收尾：取消运行中的
  轮次，等 Agent 协程停下（`TurnHandle.drained`）再释放本进程持有的全部会话占用，
  然后才关闭数据库。不要跳回「界面自己 `ReleaseSession` 一下就返回」的写法：
  那样退出时轮次会被半途掐断，占用也可能留在表里。`ui/headless` 走同一套收尾，
  由 `-p` 的 defer 调用 `Manager.Shutdown`。
- 退出后打印告别页（`ui/tui/farewell.go`）：复用欢迎页字标，加一行感谢语，会话已经
  创建时再列出标题、会话标识和「下次用 `Tab` 挑回这个会话」的提示。告别页在备用
  屏幕恢复后写到标准输出；被外部信号取消的退出同样打印，程序出错退出不打印。

## 上下文、模型和工具

- 模型窗口与输出硬上限属于 `domain.ModelLimits`，由调用方按实际模型能力
  提供；上下文配置只描述策略。新增模型时不能用裁剪比例代替模型能力信息。
- 模型名不写死在配置里：启动时按「`EGENT_LLM_MODEL` > `~/.egent/state.json`
  选中记录 > `config.json` 遗留的 `llm.model` > 提供商模型列表第一项」确定模型，
  列表来自提供商 `/models`，取不到又没有任何候选时报错退出。选中记录写入
  `state.json`（程序读写，不碰用户手写的 `config.json`），开发模式不读写它。
  `llm.subagent_model` 为空时子 Agent 跟随主 Agent 当前模型。
- TUI 的 `/model` 只改进程级选择，**下一轮生效**：正在运行的轮次按原模型跑完，
  不在一轮内跨模型续写推理数据。模型窗口按每次 `contextmgr` 调用传入
  （`domain.ModelLimits`），管理器实例和估算校准不重建；限制变化时重置估算
  校准倍率。
- 上下文窗口由 `config` 的内置模型表按模型名解析。主流模型族在
  `model_catalog.go` 中校准；其余模型使用 `model_catalog_generated.go` 的
  models.dev 完整快照。查询时先匹配校准模型族和内部路由，再查精确 ID；
  同一 ID 在多个提供商窗口不一致时取较小值。常见网关、厂商和 Bedrock
  路由前缀会逐层去除。未知模型使用 `1000000`（100 万）保守默认值；单次输出
  上限固定为 `32768`，运行时不请求模型目录接口获取窗口。
- 模型响应因达到 `max_tokens`、工具参数无法解析、暂停或未知原因提前结束时，
  不执行该响应中的工具调用；保留安全文本并向模型写入运行时反馈，由模型自行
  决定后续步骤。
- 轮次步数按 `Agent.StepBudgetWarnings` 逐级提醒而不是硬停：命中阈值时注入
  一条 `MessageSourceAgent` 运行时提示（已用步数和剩余步数），
  由模型判断是否收尾，不阻断工具调用；序列末项是本轮硬停点，该步不再提供
  工具，模型只能写收尾正文，因此轮次以正常结果结束。不在 `agent/` 之外维护
  第二套步数计数。
- 同一工具配合同一参数（键顺序无关）连续重复时，按第 3、6 次注入运行时提醒，
  只提醒不阻断调用；成功调用 `send_message` 或人类插话会重置计数，其他调用
  只要不同就从头计数。重复链按轮次保存在内存，会话恢复后从零开始。
- 模型提前停止、步数预算、重复调用这三类运行时反馈共用 `agent/notice.go` 的
  消息构造与投递（持久化、加进本轮上下文、发布 `EventInputInjected`），触发
  条件和文案由各自文件维护，不合并成统一的通知调度器。
- 上下文裁剪操作请求副本，保持工具调用与结果成组完整。工具结果写入消息日志
  时保留工具实际返回的内容，模型上下文使用裁剪后的副本；两者不混用。
- 上下文压缩有两个入口，入参和摘要逻辑完全一致，只有触发条件和保留量不同：
  `PrepareRequestWithCompaction` 是轮次内自动压缩，按窗口阈值裁剪后摘要，保留量
  按 `RetainTokens`（`RetainRatio` 对应的窗口比例）——它由超出预算触发，丢弃量
  天然足够大，且需要为后续步骤预留窗口空间；`CompactSession` 是主动压缩，不看
  窗口阈值，只要还有值得压缩的更早历史就压缩，保留量按历史自身比例
  （`compactRetainRatio`，最近一半），因为手动触发时历史长度与窗口无关，按窗口
  比例保留会导致只能压动一两组消息、摘要比被替换历史更长而必然失败。可压缩
  部分低于 `compactMinDropTokens` 时直接返回 nil，不调用摘要模型。两者都直接
  复用 `retentionStart`，不再单独定义轮数上限。两者都由调用方传入消息列表，
  `contextmgr` 不依赖仓储。轮次内自动压缩用的是 Agent 内存里的本轮历史（含尚未持久化的当前
  步骤），不能改成读库，否则会丢掉当前轮；主动压缩由 Runtime 从仓储加载后传入。`ReActAgent.persistCompaction`
  是两者共用的检查点落库路径。`Manager.CompactSession` 只在会话没有运行中轮次时
  调用并刷新会话缓存；压缩不启动轮次，也不并入当前运行中的轮次。只有一轮历史时
  不生成检查点。
- 压缩摘要保存为 `ContextCompaction`。恢复模型可见历史时使用
  `domain.BuildVisibleMessages`，应用最新摘要及历史遮蔽记录，不重复发送被
  摘要替代的原始消息。摘要失败沿用既有错误报告和确定性裁剪路径。
- 提供商请求及响应转换集中在 `llm/`，保持 `domain.LLM` 的 `Generate` 与
  `Stream` 语义一致，保留工具调用、停止原因、用量和推理数据的正确映射。
- 主模型请求由 `agent/` 在模型中间件外层统一重试，最多 3 次总尝试；`llm/`
  只负责把临时传输错误、`408`、`409`、`429`、`5xx`，以及「正常结束却没有任何正文、
  工具调用或搜索结果」的空响应标记为可重试，Agent 不直接依赖提供商 SDK。空响应
  由两个适配器共用 `hasAnswerParts` 与 `emptyAnswerError` 判定，达到 `max_tokens`
  的截断不归入此类，仍走 Agent 的截断处理。流式响应一旦发布过增量就不再重试，
  避免重复输出；
  两个官方 SDK 在客户端创建时关闭自动重试，防止重试次数叠加。每次实际重试
  前发布 `EventModelRetry`，携带下一次尝试序号、总次数、退避时间和上次错误；
  TUI 只在运行状态栏动态显示重试进度，不写入 transcript。
- 工具实现 `Definition`、`Execute`、`IsConcurrencySafe`。复用现有参数解析、
  路径处理、错误结果和输出限制辅助函数。执行失败通过 `ToolResult.IsError`
  明确表达。文件与命令工具按 `ToolExecutionContext.WorkingDirectory`（会话
  记录的工作目录）解析相对路径和命令目录，缺失或非绝对路径时回退注册时的
  默认根目录。
- 目前只有 `bash` 设置工具级超时：结构体持有 1 小时上限，默认执行 3 分钟，
  `timeout` 参数只能在 1 小时内调整。其他工具不设置工具级超时，但仍需响应
  `context` 取消；`bash` 超时作为错误工具结果返回模型，不直接终止轮次。
  命令在独立进程组中启动，取消与超时结束整组，避免 `go test` 这类子树在轮次
  结束后继续读写工作区。
  不再为超时新增工具接口或 Agent 外层超时。
- 工具在轮次使用前完成注册，使用期间保持集合与定义顺序稳定，避免数据竞争
  和无谓的提示缓存变化。
- 配置统一由 `config.Load` 读取，分开发模式和用户模式：当前目录 `.env` 含
  `EGENT_` 变量时只读 `.env` 和进程环境变量，不读取也不创建用户配置；否则读取
  `~/.egent/config.json`，缺失时自动生成模板。进程环境变量在两种模式下都优先。
  用户配置文件用 JSON，由 `config/home.go` 固定定位到 `~/.egent`、生成模板和
  严格解析，未知字段直接报错。新增配置同步更新 `config/item.go`、
  `config/home.go`、加载与校验逻辑、`.env.example`、`README.md` 及对应测试；
  `domain` 和核心循环不自行读取环境变量。
- 联网搜索使用提供商原生服务端工具：OpenAI Responses 的 `web_search`、
  Anthropic Messages 的 `web_search_20250305`，由 `EGENT_WEB_SEARCH_ENABLED`
  控制并复用模型凭据，不引入第三方搜索 API key。结果归一化为
  `domain.WebSearchPart` 持久化，由观测层展示；TUI 不把搜索来源拼进助手
  正文；回传请求时跳过服务端块，避免跨轮重复搜索。

## 技能与 MCP

- Skills 是提示词层：清单（名称 + 一行说明）注入运行时上下文，正文由 `skill`
  工具按需加载。不实现 `allowed-tools` 之类的技能级权限，工具限制继续走工具集
  与运行时策略。
- TUI 斜杠菜单同时列出系统命令和技能，按「系统」「技能」两组渲染：系统命令按前缀
  匹配，技能按名称子串匹配，选中技能后补全为 `/技能名 `。菜单只在整段输入以 `/`
  开头且不含空白时出现，改动这块要同步 `syncSlashMenu`、`slashMenuVisible` 和
  `slashMenuView` 三处。
- `/技能名` 的正文注入在组装 `domain.TurnInput` 时完成
  （`catalog.MentionedSkillMessages`），由发起轮次的一方调用，`runtime` 不感知技能；
  注入消息 `Role` 为 `user`、
  `Source.Kind` 为 `skill`、`Source.SkillName` 记录技能名，随本轮输入一起持久化。
  正文上限 8 KB，超限截断并附说明；隐式匹配仍然走 `skill` 工具。为避免路径被
  当成技能引用，`/` 前面是字母、数字或路径字符时跳过。
- 技能根目录固定为 `~/.agents/skills` 和「仓库根目录到当前目录」逐层的
  `.agents/skills`，越靠近工作目录优先级越高；只扫描直接子项。`SKILL.md` 的
  `name` 必须是小写 kebab-case，`description` 必填，且不校验名称与目录名一致。
  单个文件不合法时记录告警并跳过，不中断其余技能的发现。
- MCP 服务器配置放在独立的 `mcp.json`（默认 `~/.egent/mcp.json`，可用
  `EGENT_MCP_CONFIG` 覆盖），不塞进 `config.json`；结构化服务器列表需要独立
  文件，开发模式的 `.env` 无法表达。
- MCP 服务器配置只有一个 `config.MCPServer`：它同时是 `mcp.json` 的单条配置和
  运行配置，解析时先写默认值再解码覆盖，缺失字段保持默认，因此不需要指针字段
  或额外的 DTO；`mcp` 包直接消费 `config.MCP`，不做结构体复制或逐字段搬运。
- 启动超时和工具调用超时固定为全局配置（`mcp.json` 顶层的
  `startup_timeout_seconds` / `tool_timeout_seconds`），不再逐服务器配置；时长
  字段统一使用 `config.Duration`，在 JSON 中表示为秒数。
- 不提供逐服务器的 `env` 字段：stdio 子进程直接继承 egent 的进程环境变量，需要
  的变量由启动 egent 的环境提供。
- `command`、`args`、`cwd`、`url`、`headers` 的值都支持 `{{VAR}}` 引用环境变量，
  加载时展开，凭证不写入 `mcp.json`。必需字段引用取不到值时直接报错，`headers`
  取不到值时丢弃整条请求头；占位符非法一律报错。不提供独立的 `env_headers`。
- 只支持 stdio 与 streamable HTTP，不引入 legacy SSE 和第三方 MCP SDK 封装层。
  工具在模型侧命名为 `mcp__<server>__<tool>`，超过 64 字符或含非法字符时清理
  并追加稳定哈希；原始工具名单独保存，不从公开名反解析。
- MCP 工具默认独占，只有工具自己声明 `readOnlyHint` 时才允许并发；不提供服务级
  并发开关，因为同一服务器的不同工具可并发性往往不同。`isError` 必须映射为
  `ToolResult.IsError`，图片经 `pkg/imageproc` 处理，其余富内容降级为显式文本说明。
- 服务器连不上或列工具失败只记录告警并跳过其工具，不阻断启动；配置本身非法才
  直接报错。
- MCP 在后台加载，界面先启动；加载完成前 TUI 拦截 `submit()`，保证工具集合在任何
  轮次读取注册表之前就已确定。`startMCPLoad` 必须在 `newManager` 的所有同步工具
  注册之后调用，因为 `domain.ToolRegistry` 没有锁，协程不能和同步注册并发写。
- 加载结果在输入框上方展示：`tui.Options.MCPLoading` 与 `MCPReady` 投递结果，
  由 `mcpStatusView` 渲染，加载完成后停留 `mcpStatusLingerTime` 自动消失，发消息
  也会立即隐藏。不写到标准输出，避免和终端界面抢屏。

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
| 新增或修改技能机制 | `skills/`、`prompts/prompt.go` 的运行时上下文、`app/` 装配、`ui/tui/slash.go` 与 `ui/tui/language.go` 的 `/` 选择器；验证根目录优先级、frontmatter 边界和 `skill` 工具失败路径。 |
| 新增或修改 MCP 接入 | `config/mcp.go`、`config/item.go`、`mcp/`、`app/`、`.env.example`、`README.md`；验证传输、命名冲突、结果投影、并发声明和关闭顺序，测试用假服务器不依赖外部进程。 |
| 新增模型提供商 | `domain/llm.go`、`llm/factory.go`、现有适配器、配置和环境模板；验证请求转换、流式与非流式响应。 |
| 修改消息分段或来源 | `domain/part.go`、`domain/message.go`、仓储 JSON 编解码、两个 LLM 适配器，以及上下文处理。 |
| 新增持久化字段或实体 | 领域类型、对应仓储文件、SQL 迁移、`database.Database` 装配；需要核心层访问时沿用实体接口。 |
| 修改 ReAct 或中间件 | `agent/react.go`、`agent/middleware.go`、`agent/agent_test.go`、`agent/parallel_test.go`。 |
| 修改链路追踪 | `observability/`、`config/` 的 `Observability`、`.env.example`、`app/`、`docs/observability.md`；验证 span 层级、内容开关、OTLP 认证头和关闭刷新。 |
| 更新内置模型窗口 | `config/model_catalog.go`、`config/model_catalog_generated.go`、`config/llm_test.go`；生成数据时从 models.dev 快照运行 `go run config/internal/cataloggen/main.go`，并复核主流模型校准覆盖。 |
| 修改事件或轮次生命周期 | `domain/turn_event.go`、`agent/stream.go`、`runtime/turn.go`、`runtime/event_hub.go` 及其测试。 |
| 新增或修改前端入口 | `main.go`、`app/`、`ui/tui/client.go`、`ui/headless/headless.go`、`runtime/session.go`、`runtime/event_hub.go`、`docs/resource-usage.md`；前端自己组合 `CreateSession`/`SubscribeSession`/`StartTurn` 并消费事件，装配统一走 `app.New`，无头入口启动前等待 MCP 加载完成。 |
| 新增评测题目或改评测脚本 | `eval/run.sh`、`eval/tasks/<name>/`（`task.md`、`work/`、`check.sh`、`tests/`、`env`）、`eval/README.md`；题目必须自包含，判定脚本要先用初始状态确认失败、再手工修好确认通过。 |
| 修改子 Agent 或消息注入 | `domain/inbox.go`、`runtime/subagent.go`、`runtime/session_tree.go`、`runtime/interject.go`、`runtime/subagent_test.go`、`ui/tui/switcher.go`（子会话清单）。 |
| 修改会话 Agent 或工具引用 | `domain/session.go`、`domain/tool.go`、`storage/sqlite/repository/session.go`、SQL 迁移、`runtime/session_agent.go`、`runtime/runtime.go`、`app/`、`ui/tui/slash.go`。 |
| 修改压缩或历史恢复 | `contextmgr/`、`agent/compact.go`、`runtime/compact.go`、`domain/message_surface.go`、`storage/sqlite/repository/compaction.go`、`runtime/persistence_sqlite_test.go`、`ui/tui/slash.go` 的 `/compact`。 |
| 修改终端交互或渲染 | `ui/tui/`、`domain/turn_event.go`、`domain/tool.go`、`runtime/event_hub.go`；验证流式 Markdown、灰色运行状态、斜杠菜单、工具长输出、文件 diff 和窄屏布局。 |
| 修改会话切换器 | `ui/tui/switcher.go`、`ui/tui/model.go` 的 `handleKey`/`Update`、`ui/tui/client.go`、`runtime/session_tree.go`（`SessionEntry`）、`runtime/session.go`（`ListSessionEntries`）；验证 Tab 优先级、按目录分组与子代理会话嵌套、当前会话的强调样式、当前会话运行中的脉冲圆点、切换后沿用运行中轮次状态，并跑 `go test ./ui/tui -update-frames` 复查整帧排版。 |
| 修改跨进程会话占用 | `domain/repository.go`、`storage/sqlite/repository/session_lease.go`、SQL 迁移、`runtime/lease.go`、`runtime/runtime.go` 的 `startTurn`、`app/app.go`；验证占用冲突、心跳刷新、进程退出释放、过期接管和界面只读提示。 |
| 修改 npm 发布 | `npm/package.json`、`npm/bin/egent.js`、`npm/packages/*/package.json`、`scripts/build-npm.sh`、`scripts/publish-npm.sh`、`.agents/skills/egent-npm-release/SKILL.md`、`README.md`；先跑 dry-run，再按平台子包、主包顺序发布；凭证通过 `EGENT_NPM_USERCONFIG` 指定的 `.npmrc` 传入，不写入全局 `~/.npmrc`；每轮发布结束后清理 `npm/packages/*/bin/` 与 `npm/*.tgz`。 |
| 修改系统提示词或运行时上下文 | `prompts/`、`agent/react.go`、`llm/openai.go`、`llm/anthropic.go`、`contextmgr/estimate.go`、`app/`；验证 system/user 分流、AGENTS.md 顺序和 token 预算。 |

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
```

终端界面（`ui/tui`）额外按下面三层验证，不要在执行会话里直接启动全屏 TUI：
没有终端应答窗口尺寸和 OSC 11 查询，进程会卡住不渲染也不退出。

- 布局：`go test ./ui/tui`。`TestFrameSnapshot` 用 `ui/tui/testdata/frames/` 下的
  宽屏、窄屏整帧文本固定排版；改版式后跑 `go test ./ui/tui -update-frames`
  重写快照并复查差异。
- 配色：`theme_surface_test.go` 断言薄层底色和正文色数值；需要目视时运行
  `EGENT_TUI_FRAME_DIR=log/tui-frames go test ./ui/tui -run TestDumpFramePNG`，
  再打开 `log/tui-frames/*.png`。位图字体没有中文字形，图片只用于判断配色、
  留白和对齐，不用于验证字形。
- 真实交互和终端观感由人本地 `go run .` 确认；帧快照或包测试通过不代表
  终端里的实际效果已验收。

## 外部源码研究

研究 DeepSeek Harness 时，只以官方 GitHub 仓库的源码、提交记录和发布 tag
为准。不要解包或依赖本机 App 内的 `node_modules`；需要运行时先确认要核对的
版本，再通过 GitHub 页面、raw 文件、API 或官方仓库的浅克隆读取对应源码，
并注明仓库和 commit/tag。
