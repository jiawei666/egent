# 内核 Protobuf 与 ConnectRPC 契约设计稿

> 施工期文档。协议定稿后提炼为 `docs/protocol.md`。迁移协议源文件时同步更新生成脚本并复验生成结果。

**状态：第二稿已实现。** [ADR 0005](../adr/0005-connectrpc-clients.md)已确定统一契约和独立内核。协议源文件统一放在仓库根目录的 [`proto/egent/v2/`](../../proto/egent/v2/)，`scripts/gen-proto.sh` 在同目录生成 `.pb.go`，在 `egentv2connect/` 子目录生成 Connect 客户端和服务端接口。七个服务在 `server/` 实现。命名空间 `egent.v2` 仍是临时名，发布版本号未定稿，字段仍可能调整；协议方法已接线不等于全部业务语义通过验收。不要把草案类型引入领域或应用层。

八份 `.proto` 定义七个服务、28 个方法。下表和测试编号解释调用语义，字段以文件为准。入口实现位于 `server/`。一个数据目录只有一个内核实例，客户端发现不到内核时自行启动它，随后所有客户端共用同一进程；见 [ADR 0006](../adr/0006-single-kernel-instance.md)。连接凭据、TLS 与授权策略由部署设计解决，未完成之前只监听回环。

## 从第一稿迁移

| 新契约 | v1 对应能力与变更 |
| --- | --- |
| [SystemService](../../proto/egent/v2/system.proto) | 保留 `GetInfo`、`ListModels`、`SelectModel`、`ListSkills`、`Shutdown`。显式返回实例身份、协议版本和能力，按权限隐藏主机目录及日志路径 |
| [SessionService](../../proto/egent/v2/session.proto) | `CreateSession`、`ListSessions`、`GetSession`、`HoldSession`、`CloseSession`、`ListSubagents`。快照单独返回活动轮次、占用与历史上界。主会话 ID、类型、系统指令由内核产生，子会话只由委派创建 |
| [ConversationService](../../proto/egent/v2/conversation.proto) | 从 `GetSession.messages` 分出 `ListMessages`。区分可写 `UserInput` 和只读 `Message`，保留分段与来源，去掉供应商私有载荷 |
| [TurnService](../../proto/egent/v2/turn.proto) | 保留 `StartTurn`、`InjectInput`、`CancelTurn`。新增 `GetTurn`、`ListTurns`、`WaitTurn`，原 `GetTodos` 改为 `GetTurnPlan`。终态可脱离事件流读取 |
| [GoalService](../../proto/egent/v2/goal.proto) | 保留 `GetGoal`、`CreateGoal`、`UpdateGoalObjective`、`PauseGoal`、`ResumeGoal`、`ClearGoal`。去掉对外版本字段，变更按最新状态判定是否可执行；续行结果独立返回 |
| [ModelContextService](../../proto/egent/v2/model_context.proto) | 接管 `CompactSession`，增加 `GetModelContext` 查询估计量与最近检查点。用量及压缩状态与历史分开 |
| [EventService](../../proto/egent/v2/event.proto) | `WatchEvents` 从轮次服务移出。服务端单向流，新增就绪首帧，后续 `oneof` 事件载荷，完成、失败、取消共用终态投影 |
| [公共消息](../../proto/egent/v2/common.proto) | 原 `client_request_id` 归入 `Command.request_id`。`Failure` 服务于命令错误详情和已接受后的业务失败。错误分类按客户端处理方式设计，内部哨兵可多对一 |

原稿 23 个 RPC 均有去向，新增五个查询。主动创建子 Agent、关闭子 Agent、任意写消息、写清单、模型调用、直接执行工具、目标完成和阻塞仍走内部受控路径。切换会话、退出 TUI、展示历史、拼接增量、复制、快捷键和进程发现由客户端或宿主处理。

## 命令与一致性

只有 `StartTurn` 读取 `Command.request_id`。客户端按下表处理响应丢失。其余变更尚无按请求 ID 回放结果的保证。

| 命令 | 当前行为与重试边界 |
| --- | --- |
| `StartTurn` | 非空 `(session_id, request_id)` 与请求指纹随接受事务落库。同键同参返回原凭据，异参返回 `REQUEST_CONFLICT`，拒绝时不留成功凭据。空键跳过去重。需重试的调用方应保留原键，不能靠同文提示词去重 |
| `InjectInput` | `NEXT_STEP` 进入内存，消费后才写历史。`NEXT_TURN` 立即写入 `pending_inputs`，下一次接受时同事务消费。两者重发都可能重复投递，不能自动重放 |
| `CancelTurn` | 已结算且句柄仍在时重复取消返回原终态。重启后按 `GetTurn` 查询持久记录，不能依赖旧句柄 |
| 会话创建、持有、关闭 | 先查询会话和持有状态。创建响应丢失时再次创建可能产生新会话 |
| 目标变更、`CompactSession` | 先回读目标或检查点，检查是否已经生效。重复请求可能触发新的业务操作 |
| `SelectModel`、`Shutdown` | 核对当前模型或内核实例，不能把原请求直接应用到已变化的状态或新实例 |

### 查询与编码
- 页大小建议缺省 50、最大 200，越界拒绝。续页使用相同筛选参数和服务端不透明令牌。历史按会话消息序号升序读取 `(after_sequence, through_sequence]`，上界缺省时在第一页固定。轮次按序号降序并固定首屏上界。会话按最近更新倒序、ID 破同值，变化时按 ID 合并并刷新首页。子会话按创建时间、ID 升序，根单独返回。最后一页令牌为空。令牌失效从首页重读。
- 未知枚举和未设置的必要 `oneof` 输入拒绝。响应中新变体容许降级展示。时间使用 UTC，64 位序号按无损整数处理。字段号、枚举值发布后不复用，删除时 `reserved`。应用层只接收转换后的用例参数。

## 关键操作规则

| 调用 | 成功语义与约束 |
| --- | --- |
| 获取能力、模型与技能 | `GetInfo` 返回实例启动后稳定的随机实例标识。建议公布 `model.select`、`host.shutdown` 等可用能力，能力提示不替代授权。MCP 加载期间轮询，完成后显示部分失败。`SelectModel` 要求当前值匹配 `expected_current`，全局切换需授权。技能按会话目录或获准的主机目录解析，返回清单，内核在接受输入前展开选定技能 |
| 会话 | 空工作目录使用内核配置的默认目录。读取不取得持有权，`HoldSession` 让当前客户端持有该会话的写入权，其他客户端仍可读且不能写。持有权按请求头 `Egent-Client-Id` 区分客户端实例，它只用于区分发起者，不是认证凭据；心跳超时或显式断开后交接，内核与已接受的轮次都不受影响。关闭后历史可查、列表隐藏，拒绝新轮次。运行中关闭按[会话规格](../domain/session.md)执行。`ListSubagents` 从获准的根或子会话定位同一棵树，仅返回调用者可见项 |
| 提交输入 | 至少一条非空输入，附件限定允许的图片和 PDF，文件名不解析成主机路径。按授权、类型、大小和来源校验；未支持的 URL 拒绝，禁止任意服务端抓取。新任务和插话必须分流，不把忙自动转换为插话。`NEXT_STEP` 与 `NEXT_TURN` 显式指定。`NEXT_TURN` 投递即落库，`NEXT_STEP` 入箱成功不保证消费或持久化 |
| 启动与终态 | 遵循 [ADR 0002](../adr/0002-turn-acceptance.md)。接受前拒绝用 RPC 错误，接受后由 `Turn` 表示 `ACCEPTED → RUNNING → COMPLETED / FAILED / CANCELED / INTERRUPTED`。初始化错误、取消和进程中断允许从 `ACCEPTED` 直接结算，开始时间可缺席。终态不可覆盖。失败和中断有 `failure`，成功通过 `final_message_id` 指向已提交最终消息。`GetTurn` 和 `WaitTurn` 同时返回可展示的最终消息。旧库没有可靠轮次记录的历史不补造状态 |
| 等待、取消与计划 | `WaitTurn` 对已结束轮次立即返回，等待到期仅终止等待。`CancelTurn` 返回当时状态，若仍未结束，另开等待确认。建议对已终态的重复取消返回原终态，插话则拒绝。`GetTurnPlan` 取当前或最近一轮清单，下一轮从空开始，不承诺保留历次计划 |
| 目标 | 空目标返回成功且无 `goal`。普通创建要求不存在，替换已完成或阻塞目标按目标状态判定。其余变更读取最新目标后按领域规则判断是否允许，不允许时返回对应原因，不静默覆盖状态；客户端基于旧内容提交的修改可能被最新状态拒绝，需要重新读取。创建后首轮已接受则返回 ID，忙时延后，其他失败用 `continuation.failure` 表示。成功保存的目标不会因启动失败回滚。恢复沿用目前只改状态的语义。查询最新额度用 `GetGoal` |
| 模型上下文 | `GetModelContext` 仅返回授权展示数据，估算缺席与零分开。手动压缩与执行互斥，无收益时 `compaction` 缺席，摘要失败返回错误。自动失败事件允许后续降级执行。原始历史始终可按权限读取 |
| 关机 | 只允许宿主管理者针对指定实例执行。确认接收后停止新任务，按关闭流程等待清理。连接中断时重新发现实例，不能把关机请求重放到新实例 |

## 快照与实时流

1. 客户端为指定会话建立 `WatchEvents`。服务端在同一会话的发布顺序中注册观察者并捕获已发布水位，随后读取一致的持久快照。注册之后的事件暂存，先发 `ready`，再按序投递水位之后的事件。捕获失败或暂存溢出结束订阅，不能静默跳帧。禁止在数据库事务中等待网络。
2. 收到首帧才启动要求完整实时观察的任务。客户端在独立读循环接收事件，并按快照给出的消息上界分页补历史，按 `(session_id, sequence)` 去重。快照读取可能包含水位之后已经提交的内容，事件对持久状态只做刷新提示，终态不会因迟到的开始事件回退。先订阅再读取目标、清单、子会话与模型上下文，期间收到相关 `changed` 时再刷新。
3. `event_sequence` 在实例与会话内连续递增。每个可见订阅者应获得连续序列，敏感内容按权限裁剪。`turn_event_sequence` 只标识原轮次事件，资源通知可为零。主机重启更换实例标识。出现序号缺口、慢订阅断开或实例变化时放弃旧流，重新建立快照。没有跨进程事件重放承诺。
4. `turn_started.new_messages` 仅为新追加的初始消息。`input_injected` 表示已消费且写入的输入或运行时提醒。`model_delta` 临时展示，按轮次与步骤归并，`model_completed` 结束该步模型输出。工具按 `call_id` 关联。纠错、工具结果等并非都有独立消息事件，历史提交后发 `RESOURCE_HISTORY`，客户端从最后已同步的历史上界增量补读。
5. 接受、目标、计划、子会话、关闭和检查点提交后发布对应的变更提示。`turn_finished` 只在终态已持久化后发出。未收到终态或流提前结束时对已知 ID 调 `GetTurn` 或 `WaitTurn`。实例异常退出可在恢复后由查询返回 `INTERRUPTED`，不要求原流发送最后一帧。

## 错误与重试

命令失败用 Connect 状态和 `Failure` 详情，`message` 仅用于展示。下表省略 `REASON_`。业务终态失败由成功的查询返回，客户端不得把查询重试解释为重新执行。

| Connect 状态 | 原因 | 客户端动作 |
| --- | --- | --- |
| `invalid_argument` | INVALID_INPUT | 修正参数、附件或翻页条件 |
| `not_found` | NOT_FOUND、TURN_NOT_FOUND | 刷新可访问资源 |
| `failed_precondition` | SESSION_CLOSED、SESSION_BUSY、SESSION_OCCUPIED、TURN_NOT_RUNNING、GOAL_LIMIT、INVALID_STATE、MCP_LOADING、OUTCOME_UNKNOWN | 读取当前状态，必要时等就绪。结果未知时不要自动重提 |
| `already_exists` | GOAL_EXISTS、REQUEST_CONFLICT | 用户明确新意图后再生成新键 |
| `aborted` | GOAL_CONFLICT、REQUEST_PENDING | 按最新目标状态重新确认意图。原操作处理中只用原键查询式重试 |
| `resource_exhausted` | SUBSCRIBER_LAGGED | 重建订阅和快照 |
| `unauthenticated`、`permission_denied` | UNAUTHENTICATED、FORBIDDEN | 重新认证或停止访问 |
| `unimplemented` | UNSUPPORTED | 按能力降级 |
| `unavailable` | KERNEL_STOPPING | 重新发现内核并核查结果 |
| `internal` | INTERNAL、COMPACTION_FAILED | 显示脱敏提示和诊断 ID。MODEL_FAILED、EXECUTION_FAILED、INTERRUPTED 用于已接受轮次结果或事件 |

传输取消、超时及网络错误可能没有详情。超时表示调用者没有收到结果。不得返回 API 密钥、供应商原始错误、主机堆栈或未授权路径。

## 客户端契约测试（首个切片已落地）

RPC-01…06、08、09 曾通过回环往返测试（`server` 与 `client`，见[验收证据](../refactoring/evidence.md#最终验收快照)）；RPC-07 已验证实例失配、未知会话和宿主不可访问的工作目录。服务接受本机可读、可遍历的规范绝对目录，空值使用默认目录。客户端身份认证和按身份划分目录权限随 Q58 暂缓。RPC-10 已用真实 TUI 和 CLI 验证同一会话的只读观察、目标续行和退出码，见[验收证据](../refactoring/evidence.md#多客户端与工作目录)。RPC-01 的响应丢失与同键异参断言已随 `StartTurn` 持久去重通过（见[证据](../refactoring/evidence.md#q59-接受请求去重本轮)）。其他变更命令的去重按[路线图 Q59](../refactoring/roadmap.md#状态)暂缓。

| ID | 用生成的客户端驱动真实回环服务 | 预期结果 |
| --- | --- | --- |
| RPC-01 | 两个客户端同键同时提交，首次响应丢失，重启后重发，同键再换参数 | 同一轮次和一份输入，异参冲突，不二次执行 |
| RPC-02 | 接受前无效输入、接受后模型失败、结束后等待 | 首次 RPC 拒绝不留记录，后两次读同一失败终态 |
| RPC-03 | 首帧前后各提交消息，读第一页同时写入，带上界翻页 | 固定前缀无重无漏，显式上界零与缺省不同，增量补读包含新记录 |
| RPC-04 | 无订阅执行、慢订阅断开、终态帧丢失、内核重启 | `GetTurn` 可恢复结果，`WaitTurn` 不依赖订阅，实例变化刷新快照 |
| RPC-05 | 注入后立即退出、等待超时、显式取消与正常完成竞争 | 入箱与持久化可区分，断开和超时不取消，最终只有一个终态 |
| RPC-06 | 两个客户端同时改同一会话的目标，另一客户端在清除重建后提交修改 | 只有一个客户端能发起变更，接管后按最新状态判定。目标保存与首轮失败能同时展示 |
| RPC-07 | 猜测他人会话 ID、伪造来源、越权工作目录、关机、换实例重放 | 不能取得内部权限或返还敏感信息，不终止新内核 |
| RPC-08 | 二进制与 JSON 往返多段附件、失败工具、搜索、缺席估算、超大序号和未知事件 | 原有顺序和身份不丢，缺席可辨，未知增量触发合理降级 |
| RPC-09 | 切换模型、查询技能和 MCP，手动压缩无收益与失败各一次 | 后续轮次选择正确，工作目录隔离，失败与成功空结果区分 |
| RPC-10 | TUI 与 CLI 同会话，CLI 等待指定轮次时目标又开下一轮 | CLI 只输出自己轮次的最终文本和退出状态，TUI 可继续观察后续轮次 |

## 静态验证与发布前决策

在仓库根执行，输出放到临时目录。Go 生成需另备 `protoc-gen-go` 与 `protoc-gen-connect-go`。

```sh
out=$(mktemp -d)
protoc -I proto --include_imports --descriptor_set_out="$out/egent.pb" proto/egent/v2/*.proto
```

发布前由主会话核准版本号、运行中关闭语义、附件限额与 URI 策略、路径展示与授权、快照成本。协议实现要与实际用例核对，并逐项通过上表和 [INT-16 至 INT-19](../refactoring/integration.md)。
