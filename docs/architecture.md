# egent 内核整体设计

这份文档说明内核的运行方式和已确定的领域边界。领域包按 [ADR 0007](adr/0007-agent-conversation.md) 的目标结构列出，迁移验收以[路线图](refactoring/roadmap.md)为准。业务术语见[通用语言](../GLOSSARY.md)，决策原因见`docs/adr/`，施工进度见[重构文档](refactoring/README.md)（临时，完成后删除）。

`main.go` 分派内核服务（`kernel/`）、命令行（`entry/cli/`）和终端入口（`entry/tui/`）；后两者通过 `entry/client/` 发现或启动共享内核。

## 1 定位与系统上下文

内核服务于编程智能体。**智能体**负责计划、委派、判断证据是否充分和是否完成；**内核**保证生命周期、并发、限额和一致性，不代替智能体决策，也不做工作流引擎。见 [ADR 0001](adr/0001-agent-kernel-responsibilities.md)。

```mermaid
flowchart LR
    subgraph Clients["客户端"]
        TUI["TUI"]
        CLI["egent -p"]
        Mobile["手机端 · 规划中"]
    end

    Clients -->|"Protobuf + ConnectRPC"| IF

    subgraph Kernel["内核进程"]
        IF["server 协议服务"] --> APP["application 应用层"]
        APP --> DOM["domain 领域层 · 一个限界上下文"]
        INF["infrastructure 基础设施层"] -.实现接口.-> DOM
        INF -.实现接口.-> APP
    end

    INF --- SQLite["SQLite · 数据目录锁"]
    Host["kernel"] --> IF
    Host --> INF
```

客户端只提交用户意图，角色、来源、序号、父轮次等内部身份由内核生成。客户端断开不取消已接受的**轮次**。

## 2 四层结构与依赖方向

| 层次 | 路径 | 职责 |
| --- | --- | --- |
| 入口 | `kernel/`、`entry/` | 内核进程装配与生命周期（`kernel/`）；终端界面与一次性命令客户端（`entry/tui/`、`entry/cli/`） |
| 协议服务 | `server/` | 实现 Connect 服务，转换请求、错误与事件，检查客户端持有权 |
| 协议客户端 | `entry/client/` | 发现或启动内核，收发 Connect 消息与事件流（`entry/tui/`、`entry/cli/` 共用） |
| 应用 | `application/` | 编排六个入口的用例，管理执行资源、中间件、持久化和事件投递 |
| 领域 | `domain/` | 智能体（Agent）与对话（Conversation）的业务规则和公开值类型 |
| 基础设施 | `infrastructure/` | SQLite 与目录锁、模型提供商、工具、技能发现、工作区、MCP 与观测 |

`kernel/` 装配应用、Agent 和具体实现，并构造协议服务、挂载路由。`server/` 只实现各 RPC 并调用应用用例。应用与领域均不导入协议、服务端或基础设施。协议客户端 `entry/client/`、`entry/tui/`、`entry/cli/` 只依赖 `proto/egent/v2`、`config` 与 `pkg`（见 [ADR 0010](adr/0010-clients-depend-on-proto-only.md) 与 [ADR 0011](adr/0011-client-and-kernel-directories.md)）；分层依赖由 `guardrail/layers_test.go` 检查。目录与接口归属见 [ADR 0003](adr/0003-kernel-layers.md) 和 [ADR 0004](adr/0004-consumer-interfaces.md)。

`application/` 按六个用例入口分包，另有一个共享运行时包和执行支撑包：

```text
application/
├── application.go   Manager 装配、Agent 注册与退出排空
├── runtime/         共享运行状态与轮次句柄：内核锁、会话缓存、轮次句柄、父子索引、启动名额
├── sessions/        Sessions：会话创建、加载、列表、会话树、关闭、历史与快照
├── turns/           Turns：StartTurn/StartTurns、插话、取消、等待、清单与结算
├── goals/           Goals：目标生命周期、首轮补偿、目标续行与工具入口
├── events/          Events：会话事件订阅与广播
├── collaboration/   Collaboration：子 Agent 委派、消息投递、等待与回收
├── modelcontext/    ModelContext：估算与主动压缩
├── agent/           执行器：ReAct Agent、模型步骤、工具调用与压缩执行
├── model/           模型调用端口
└── tool/            工具注册与调用端口
```

依赖只能向下：`collaboration → turns → {sessions, events, goals}`，`modelcontext → sessions`，用例包与 `runtime` 再依赖 `agent`、`tool`；根包 `application` 只做装配。目标续行要启动轮次、轮次结算又要问目标能否续行，用 `goals.Starter` 端口注入打断循环。允许的边登记在 `guardrail/application_test.go`，见 [ADR 0009](adr/0009-application-use-case-packages.md)。

`application.Manager` 只负责装配、注册与生命周期。`NewManager` 和 `NewManagerWithRepositories` 都创建唯一的 `runtime.State`，统一保护会话缓存、启动名额、轮次句柄、父子索引与工具就绪。`kernel` 按用例注入仓储端口。历史查询由 `sessions.Sessions` 提供，协作工具使用 `collaboration.Collaboration`。

`application/agent/` 执行智能体给出的决策，管理推理与工具调用所需的资源、中间件和写入。调用端口位于 `application/model/` 和 `application/tool/`。技能发现与加载位于 `infrastructure/skills/`。

## 3 限界上下文与子域

内核是一个限界上下文，两个核心子域的依赖方向为 **Agent → Conversation**。

子域是业务划分，Go 包是封装与依赖边界：一个子域由若干包组成，包之间同样单向依赖。

```text
domain/agent/                    智能体子域
├── session/       会话聚合：会话、目标、工具引用
├── turn/          轮次聚合：接受、生命周期、收件箱、清单、终态、事件
├── loop/          智能体循环：步骤、预算、决策、纠错
├── collaboration/ 协作规则：委派、消息寻址、子会话回收
├── model/         模型交互：完整请求、响应事实、重试策略
└── tool/          工具执行：工具定义与并发分批

domain/conversation/             对话子域
├── message/       消息实体与内容分段
├── history/       消息追加与可见历史投影
└── modelcontext/  预算、估算、裁剪、压缩与用量锚
```

子域内的业务规则归属：

| 核心子域 | 领域包 | 业务规则 |
| --- | --- | --- |
| 智能体（Agent） | `domain/agent/` | 会话与轮次生命周期、目标、协作、完整模型请求、智能体循环、工具调度与结果顺序 |
| 对话（Conversation） | `domain/conversation/` | 消息追加与关联、模型可见历史、预算、估算、裁剪、压缩检查点与用量锚 |

`guardrail/domain_test.go` 登记每个包的允许依赖，新增领域包必须同时登记。依赖只向下：
`conversation/message` 无内部依赖；`conversation/modelcontext` 依赖 `message`，`conversation/history`
依赖 `message` 与 `modelcontext`。智能体子域里 `tool` 只依赖 `message`，`session` 只依赖对话子域，
`model` 依赖 `tool` 与对话子域，`turn` 依赖 `session`、`model`、`tool` 与对话子域，`loop` 依赖
`turn`、`model`、`tool`，`collaboration` 只依赖 `turn` 与 `message`。

智能体有两个主要聚合根。**会话（Session）** 管理跨轮次的目标（Goal）和续行额度。**轮次（Turn）** 管理本轮清单（TurnPlan）、收件箱（Inbox）和推理步骤（Step）。新轮次可以延续同一目标，但清单从空开始。聚合归属不要求所有成员作为字段一起加载或存入同一张表。

两处跨聚合的依赖按「跟着规则走」处理：会话条目 `turn.SessionEntry`（会话与其活动轮次）随最近轮次状态归轮次包，`TurnInfo.CheckDelegation` 的方法声明也留在轮次包；会话包不反向依赖轮次包。

`model.LLMRequest.HistoryRequest()` 从完整请求提取 `modelcontext.HistoryRequest`。`PromptTokens` 是非历史部分的原始估算，`Envelope` 是请求指纹。对话结合消息、用量锚、输出上限及摘要所需的模型与基础指令，计算预算并返回模型可见历史。智能体通过 `LLMRequest.WithHistory` 将可见消息和输出上限装回完整请求，保留工具定义、指令与搜索配置。对话无需导入智能体或解释可执行工具。

### 领域代码导航

文件按具体业务概念命名，测试与实现同名并加 `_test.go`。

| 业务问题 | 包 | 规则入口 |
| --- | --- | --- |
| 会话能否继续工作、目标还剩多少额度 | `agent/session/` | `Session.IsOpen`、`Session.AcceptGoalTurn` |
| 轮次能否接收输入、如何结算和安排后续工作 | `agent/turn/` | `Turn.Enqueue`、`Turn.Finish`、`Turn.PlanFinish` |
| 本步能否执行工具、纠错或结束 | `agent/loop/` | `Loop.ExecuteStep`、`StepBudget.Decide` |
| 谁能委派和回收子会话 | `agent/collaboration/` | `TurnInfo.CheckDelegation`、`CheckChildClose` |
| 完整请求如何组装、何时可重试、工具怎样分批 | `agent/model/`、`agent/tool/` | `LLMRequest.HistoryRequest`、`RetryDelay`、`Batches` |
| 原始消息如何记录、压缩后哪些历史仍可见 | `conversation/message/`、`conversation/history/` | `Message`、`Assign`、`VisibleMessages` |
| 模型窗口内如何估算、裁剪和压缩 | `conversation/modelcontext/` | `Manager.PrepareRequestWithCompaction`、`Manager.CompactSession` |

每个包里有两层：聚合（`Session`、`Turn`、`Goal`、`TurnPlan`、`Message`…）是纯值，只提供聚合内的规则方法；
领域方法（`session.Sessions`/`Goals`、`turn.Turns`/`Todos`/`PendingInputs`、`history.Messages`、
`modelcontext.Checkpoints`）持有该包的仓储端口，自己完成「读取 → 聚合规则 → 写回」。端口定义在领域包，
基础设施实现，装配时注入；聚合不持有仓储。跨聚合的原子写不搬进领域，[轮次接受事务](adr/0002-turn-acceptance.md)
仍由应用层的 `TurnAcceptor` 提交，见 [ADR 0008](adr/0008-domain-owned-repositories.md)。

例如，目标续行的扣额规则跟随会话，接受请求的幂等规则跟随轮次。

## 4 关键不变量

1. **单会话单轮，单会话单写入客户端。** 同一会话同时最多一个运行中轮次；同一会话同时只允许一个客户端发起变更，其他客户端只能读取与订阅。两者都在内核内存中判断，不写数据库。
2. **接受即成立。** 轮次以一次短事务提交为成立时点，序号分配、轮次记录、初始输入和适用的目标额度在同一事务内完成，任一失败整体回滚。见 [ADR 0002](adr/0002-turn-acceptance.md)。
3. **提交后才执行。** 模型调用与工具执行在事务外。接受后启动失败，记录轮次失败并保留输入与额度。
4. **历史只追加。** 消息一旦写入不被改写，裁剪与摘要只影响模型上下文。
5. **上下文可裁剪不回写。** 同一份历史可以为不同模型生成不同模型上下文，压缩检查点与用量锚归对话子域。
6. **额度随接受扣减。** 目标续行额度在轮次接受事务内核验并扣减，会话忙或提交失败不扣。
7. **委派最多一层。** 子智能体不再委派，也不能使用目标与轮次清单工具。
8. **一种数据一个写入口。** 其他模块通过所有者提供的能力变更，业务工具只能经应用用例写入。
9. **断开不等于取消。** 客户端断开、订阅结束、等待超时都不取消已接受轮次，取消必须是显式命令。

### 独占关系

三个不同层次的独占，各自只处理一件事。

| 独占 | 约束对象 | 机制 | 失效方式 |
| --- | --- | --- | --- |
| 内核单实例 | 一个数据目录 | 启动时对数据目录加操作系统文件锁，迁移与恢复完成后才开始服务 | 进程退出即由内核回收 |
| 客户端持有权 | 一个会话的写入 | 协议层按客户端实例标识协调，心跳超时或显式断开后交接 | 客户端断开不影响已接受的轮次 |
| 轮次互斥 | 一个会话的执行 | 应用层在会话内只允许一个运行中轮次 | 终态结算后释放 |

只有一个内核进程，因此不再需要跨进程的会话租约、租约心跳与接管。见 [ADR 0006](adr/0006-single-kernel-instance.md)。

## 5 一次轮次的生命周期

```mermaid
stateDiagram-v2
    [*] --> 已接受: 接受事务提交成功
    已接受 --> 运行中: 启动智能体循环
    已接受 --> 失败: 启动失败
    运行中 --> 运行中: 步骤 · 请求尝试 · 工具调用 · 插话消费
    运行中 --> 已完成: 需要的结果已产生
    运行中 --> 失败: 模型或工具失败
    运行中 --> 已取消: 显式取消
    运行中 --> 已中断: 持有进程失效
    已完成 --> [*]
    失败 --> [*]
    已取消 --> [*]
    已中断 --> [*]
```

状态取值是 `turn.TurnStatus` 的六个：`accepted`、`running`、`completed`、`failed`、`canceled`、`interrupted`。接受事务把轮次记录直接写成 `running`，`accepted` 只在协议与客户端映射里出现，不落库。

终态只结算一次并持久化，事件流只是观察通道。收尾顺序是**已接受的下一步输入 → 下一轮输入 → 目标续行**，每一步都走同一条接受路径。指向下一轮的输入在投递时就落库（`pending_inputs`），接受事务成功才删除：后续启动失败、取消或进程重启都不会丢，历史只在接受后追加一次。

## 6 数据所有权与写入入口

| 数据 | 唯一写入方 | 其他模块的方式 |
| --- | --- | --- |
| 会话 | 启动路径（会话管理） | 持有会话、读取快照 |
| 轮次、收件箱、轮次清单 | 启动路径与业务工具用例（轮次编排） | 接受事务、注入输入、显式取消 |
| 消息与历史 | 追加用例（对话历史） | 追加批次，读取原始顺序 |
| 模型可见历史、检查点、用量锚 | 推理与压缩用例（对话） | 请求投影，不写历史 |
| 目标与额度 | 目标用例（目标管理） | 接受事务内的额度条件写入 |
| 委派关系 | 委派与回收用例（协作） | 投递消息与报告 |

## 7 索引

| 文档 | 内容 | 保质期 |
| --- | --- | --- |
| [通用语言](../GLOSSARY.md)、[术语导航](../GLOSSARY-MAP.md) | 业务词汇与使用规则 | 永久，随代码更新 |
| [ADR 0001](adr/0001-agent-kernel-responsibilities.md) | 智能体与内核的分工 | 永久 |
| [ADR 0002](adr/0002-turn-acceptance.md) | 轮次接受事务 | 永久 |
| [ADR 0003](adr/0003-kernel-layers.md) | 四层结构与目录可见性 | 永久 |
| [ADR 0004](adr/0004-consumer-interfaces.md) | 接口归属、模型与摘要分离、业务工具 | 永久 |
| [ADR 0005](adr/0005-connectrpc-clients.md) | 统一协议、独立内核与客户端生命周期 | 永久 |
| [ADR 0006](adr/0006-single-kernel-instance.md) | 一个数据目录一个内核进程，取消会话租约 | 永久 |
| [ADR 0007](adr/0007-agent-conversation.md) | 一个限界上下文、两个核心子域与聚合归属 | 永久 |
| [协议设计](protocol/README.md) | 第二稿 Proto 与错误语义 | 施工期，定稿后提炼为 `docs/protocol.md` |
| [重构文档](refactoring/README.md) | 迁移顺序、用例、测试矩阵 | 施工期，逐领域完成后删除 |
| [资源实测](resource-usage.md) | 运行时开销数据 | 按需更新 |
