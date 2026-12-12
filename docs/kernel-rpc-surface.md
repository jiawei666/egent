# 内核对外 proto 面：设计草案

状态：**草案，待确认**。范围：内核通过 ConnectRPC 对消费层（TUI、手机端、脚本）暴露的
proto 服务面。传输选型已在 `docs/runtime-rpc-protocol.md` 定案（ConnectRPC / HTTP-JSON /
unary 命令 + server-stream 事件），本文只回答「暴露什么、怎么切、类型怎么映射」。

草案的实体是 `proto/egent/v1/*.proto`：这批文件已经能过 `protoc` 编译，但**还没有生成代码，
也没有实现**。确认后再进入生成与实现。

---

## 1 设计目标

1. **映射而不是重造**：proto 是 `domain` 与 `core/runtime` 已有概念的投影，不引入第二套
   词汇。会话/轮次/步骤、七种内容分段、goal、清单、压缩，名字和能力都照搬。
2. **内核不感知界面**：「客户端要显示什么」不进入内核。内核只给状态与事件，界面自己排版。
   原来长在 `tui.Options` 里的四个本机字段（模型、技能、MCP 状态、日志路径）一律变成内核
   服务，客户端不再本地探测 —— 否则同一份配置要在客户端再实现一遍，离线时说法会不一致。
3. **句柄不上线**：`*runtime.TurnHandle`、`*runtime.SessionSubscription`、`EventStream`
   这些装着 channel 和闭包的对象不能跨进程。proto 里只有数据：轮次身份、消息、事件。
4. **宿主侧记账不上线**：`Session.ToolRefs`、`TurnInput.ContextAnchor`、`Compaction` 的
   遮蔽消息明细属于内核内部状态，客户端既不读也不该写。
5. **失败是枚举不是文本**：Go 错误文本不是契约。可预期失败有稳定 `ErrorCode`，文本只用于展示。

## 2 服务拆分：四个服务，按「对象的生命周期」切

| 服务 | 负责 | 不负责 |
| --- | --- | --- |
| `SessionService` | 会话的创建、读取、关闭、占用、子会话树、清单读取、主动压缩 | 执行 |
| `TurnService` | 启动/注入/取消轮次，会话事件流 | 会话本身 |
| `GoalService` | 跨轮次目标 | 本轮计划（清单归 Session） |
| `SystemService` | 内核身份与进程级能力（模型、技能、MCP、日志、退出） | 任何会话状态 |

切法依据是**生命周期**：会话可以活过进程重启，轮次只活在内存里，目标是跨轮次但依附会话，
系统能力是进程级的。同一个生命周期的东西放一个服务，方法之间就不会互相需要对方的私有状态。

**拒绝过的切法**：

- *一个大 `Egent` 服务*：22 个方法挤在一个 service 里，路径全部共用前缀，客户端只有
  「全拿或全不拿」；proto 文件也会变成一个几千行的大文件，改一处就看不清影响面。
- *按 TUI 的界面区域切*（侧边栏 / 主对话 / 底栏）：那是把界面的排版决定写进内核契约，
  换个界面就得改协议。
- *资源化 REST*（`POST /sessions`、`DELETE /sessions/{id}`）：Connect 的路径是
  `/egent.v1.SessionService/CloseSession`，不是资源风格。要资源化得再写一层门面，
  首版不做 —— 它只是同一批方法的第三种表达。

## 3 方法清单

### SessionService（8）

| 方法 | 内核对应 | 说明 |
| --- | --- | --- |
| `CreateSession` | `Manager.CreateSession` | `CreateSessionRequest` 原样映射 |
| `ListSessions` | `Manager.ListSessionEntries` | 返回 `SessionSummary`，见 §4.5 |
| `GetSession` | `Manager.LoadSession` | 元数据 + 全部原始消息 + 占用状态 |
| `CloseSession` | `Manager.CloseSession` | 只写 `closed_at`，不删历史 |
| `HoldSession` | `Manager.HoldSession` | 占用是进程级的，由内核代远程客户端持有 |
| `ListSubagents` | `Manager.ListSubagents` | 子 Agent 会话树 |
| `GetTodos` | `Manager.Todos` | 清单只读；写入是模型用的 `todo_write` 工具 |
| `CompactSession` | `Manager.CompactSession` | 没有可压缩历史时成功 + 空 `compaction` |

`SessionOccupancy` 不作为独立方法：它随 `GetSession` 和快照一起返回，少一次往返。

### TurnService（4）

| 方法 | 内核对应 | 说明 |
| --- | --- | --- |
| `StartTurn` | `Manager.StartTurn` | 只返回 `TurnInfo`，不返回句柄 |
| `InjectInput` | `Manager.Interject` | `target` = `next_step` / `next_turn` |
| `CancelTurn` | `Manager.CancelTurn` | |
| `WatchEvents` | `Manager.SubscribeSession` | server-stream，见 §5 |

**`StartTurn` 不再暴露 `parent_turn_id`。** 子轮次由内核在模型调用 `subagent` 工具时自己
启动，客户端能指定父轮次就等于能伪造子 Agent 身份。`TurnInfo.parent_turn_id` 仍然回传，
供客户端溯源与分组展示。

### GoalService（6）

`GetGoal` / `CreateGoal` / `UpdateGoalObjective` / `PauseGoal` / `ResumeGoal` / `ClearGoal`，
与 `Manager` 的六个方法一一对应。`Goal.Revision` 只回传不接收：内核现有实现不接受调用方
传版本（内部自己读改写），协议现在就跟着内核走，不做乐观并发的样子货。

### SystemService（5）

| 方法 | 来源 | 说明 |
| --- | --- | --- |
| `GetInfo` | `app.Application` | 版本、启动目录、日志路径、当前模型、窗口、MCP 状态 |
| `ListModels` | `app.Application.Models` | 模型 + 当前选择 |
| `SelectModel` | `app.Application.SetModel` | 只对之后启动的轮次生效 |
| `ListSkills` | `app.Application.SkillsFor` | 只给名称/说明/来源，不给内核本地路径 |
| `Shutdown` | `Manager.Shutdown` | 远程能杀内核，靠令牌挡住 |

`KernelInfo` 里没有 `git_branch`：它需要内核侧新增目录探测，等 TUI 真的接上来再加字段
（proto 加字段是兼容变更，不用现在占位）。

## 4 类型映射规则

### 4.1 结构体按字段直译

`domain.Session`、`domain.Message`、`domain.Goal`、`domain.TodoItem`、
`domain.ContextCompaction`、`runtime.TurnInfo`、`runtime.SessionEntry`、
`runtime.SessionOccupancy`、`runtime.SubagentEntry` 都是字段直译，不合并、不改名。

### 4.2 七种 `ContentPart` → `oneof`

`domain.ContentPart` 是接口，proto 用 `ContentPart { oneof part { ... } }` 的七个分支表达。
`ToolResultPart.content_parts` 递归引用同一个消息类型，和内核"结果可以再带图片/文档"一致。

### 4.3 `json.RawMessage` → `*_json string`

`ToolCallPart.Arguments` 与 `ReasoningPart.ProviderData` 是原始 JSON 字节。proto 用
`string` 原样承载，**不用 `google.protobuf.Struct`**：重复工具调用判定按参数内容比较，
重新序列化会改变字节与键序，判定结果就不再可信；`ProviderData` 还要原样回传给提供商。

### 4.4 时间与序号

`time.Time` → `google.protobuf.Timestamp`；`turn_sequence` / `delivery_seq` /
`Message.sequence` → `uint64`/`int64` 直传，内核已经保证单调递增。

注意：proto3 JSON 编码把 64 位整数写成**字符串**（`"12"`），不是数字。这与
`docs/runtime-rpc-protocol.md` §4.2「序号用 JSON 数字」冲突，见 §8。

### 4.5 `SessionSummary` 是一次有意收窄

会话列表每行如果带完整 `Session`，就会把每个会话几 KB 的基础系统指令一起翻页。
`SessionSummary` 只带列表要显示的字段（标题、目录、Agent 类型、轮次计数、最近轮次状态）。
完整 `Session` 只在 `GetSession` / `CreateSession` 返回。

### 4.6 错误

`error` → `ErrorInfo{code, message}`。同一消息有两个载体：

- 命令失败：Connect error detail 里的 `ErrorInfo`（JSON 形态下是 body 的 `details` 条目）；
- 事件载荷：`EventTurnFailed` / `EventStepFailed` / `EventModelRetry` 的 `error` 字段。

`ErrorCode` 与内核哨兵的对应关系写进实现，作为唯一映射表：

| 哨兵 | ErrorCode |
| --- | --- |
| `ErrStorageNotFound` | `NOT_FOUND` |
| `ErrRuntimeTurnNotFound` | `TURN_NOT_FOUND` |
| `ErrRuntimeTurnNotRunning` | `TURN_NOT_RUNNING` |
| `ErrRuntimeSessionBusy` | `SESSION_BUSY` |
| `ErrRuntimeSessionOccupied` / `ErrStorageLeaseBusy` | `SESSION_OCCUPIED` |
| `ErrRuntimeSubscriberLagged` | `SUBSCRIBER_LAGGED` |
| `ErrStorageGoalExists` | `GOAL_EXISTS` |
| `ErrStorageGoalStale` | `GOAL_REVISION_STALE` |
| `ErrStorageGoalTurnLimit` | `GOAL_TURN_LIMIT` |
| `ErrRuntimeAgentNotFound` | `AGENT_NOT_FOUND` |
| `ErrRuntimeSubagentUnauthorized` | `SUBAGENT_UNAUTHORIZED` |
| `ErrRuntimeSubagentClosed` | `SUBAGENT_CLOSED` |
| `ErrRuntimeSubagentDepth` | `SUBAGENT_DEPTH` |
| `ErrRuntimeNotImplemented` | `UNIMPLEMENTED` |
| 参数校验失败（`xxx is required`） | `INVALID_ARGUMENT` |
| 其他 | `INTERNAL` |

同时映射到 Connect 标准 code（`NotFound` / `FailedPrecondition` / `InvalidArgument` /
`Internal` / `Unauthenticated`），这样浏览器和 curl 也能按 HTTP 状态分流，不必解析 body。

## 5 事件流

### 5.1 帧类型

`WatchEvents` 返回 `stream SessionFrame`，三种帧共用一条流：

- `snapshot` —— 完整状态（会话 + 全部消息 + 占用 + 正在跑的轮次 + `delivery_seq`）；
- `event` —— 一条轮次事件；
- `heartbeat` —— 应用层心跳，20~30 秒一次。

一条流承担三件事，是因为断线重连和心跳本质上都是"这条订阅还活着吗"的问题；拆成三条流
就要三份游标和三份重连逻辑。

### 5.2 `since_delivery_seq` 与降级

- `since_delivery_seq = 0`：**先发一条 `snapshot`**，再发增量。客户端不必再单独调
  `GetSession`，也就没有了「取快照 → 订阅」之间丢事件的那个窗口。
- `since_delivery_seq = N`：内核从回放缓冲补 `DeliverySeq > N` 的事件。
- 缓冲不够（超出窗口、进程重启过）：改为发 `snapshot`。客户端的语义从「补历史」降级为
  「重发快照」—— 这也是 `docs/runtime-rpc-protocol.md` §4.5 定下的行为。

`SessionSnapshot.delivery_seq` 是快照对应的最新投递序号，客户端从这里继续推进；靠它，
客户端能对"快照 / 增量"重叠的部分去重。

**首版不实现回放缓冲**，所以 `since > 0` 一律走快照分支。协议语义与将来补齐缓冲后完全
一致，客户端代码不用改 —— 这是刻意让"降级路径"就是"先落地的那条路径"。

### 5.3 订阅先于启动

沿用内核既有约束「订阅必须先于启动轮次」：`WatchEvents` 于进入会话时打开并长期持有，
`StartTurn` 之后到达的事件才在流上。客户端如果先启动再订阅，会丢掉开头的 `turn_started`
和若干 `model_delta`，但**不会丢消息**：消息都已落库，`GetSession` 能取回。

因此 `StartTurn` 保持 unary，不改成 server-stream：

- server-stream 形态会让「整轮事件」有两条通路（会话流 + 轮次流），同一个事件要广播两次，
  客户端还得去重；
- 竞态的真正解法是"进会话即开流"，这是客户端生命周期约定，不是协议形态问题；
- 终态可以从事件流拿（`turn_completed` 带 `result`），也可以事后从消息复原，
  所以不需要一个阻塞式的「等轮次结束」方法。

## 6 幂等

所有改状态的命令带 `client_request_id`。首版只落字段、不去重；第 3 期再加
「窗口内去重」的 interceptor（按 `client_request_id` 缓存响应，窗口约 5 分钟）。
手机切网重试、TUI 重连重发都是常态，没有这一条会出现「重复启动一轮」。

## 7 鉴权与进程发现

- 内核监听 loopback TCP，`Authorization: Bearer <token>`，令牌文件 0600，本地也要令牌
  （同机任意进程都能指挥内核是不可接受的）。
- `egent serve` 单实例用文件锁 + `~/.egent/server.json`（`pid` / `addr` / `token_file` /
  `protocol_version`），客户端读它拿地址与令牌路径，进程不在时能识别出陈旧记录。
- Connect 同时接受 HTTP/1.1 与 h2c，这样 `connect-go`、curl、gRPC 客户端都能连同一个端口。

## 8 与已定协议文档的三处冲突（需要你确认）

1. **字段命名**：`docs/runtime-rpc-protocol.md` §4.2 写「字段 snake_case」。proto 的 JSON 编码
   （protojson）默认输出 `lowerCamelCase`，snake_case 只出现在 `.proto` 源文件和 Go 字段里。
   改成 snake_case 要自己写编解码层，等于放弃 Connect 的 JSON 语义、也偏离 protobuf 生态。
   **建议：protojson 默认（lowerCamelCase），输入侧两种写法都收（protojson 本来就都认）。**
2. **64 位序号**：同一条写「序号用 JSON 数字，不超过 2^53」。protojson 一律把 64 位整数编码成
   字符串（`"12"`）。**建议：接受字符串**（这也是 gRPC-JSON 生态的既定行为），客户端统一
   当字符串解析；要数字就得自己写 codec。
3. **路径前缀**：§4.1 写 `/v1.<service>/<method>`。proto 包名决定路径，本草案的包是
   `egent.v1`，实际路径是 `/egent.v1.SessionService/CreateSession`。版本号在包名里，
   不兼容变更升 `egent.v2`。以本草案为准。

## 9 落地结构（确认后按此实现）

```
proto/egent/v1/*.proto          # 协议源，已入库（草案）
api/egent/v1/*.pb.go            # 生成产物，入库；CI 校验未过期
adapters/rpc/                   # service 实现：proto ↔ runtime/app 翻译、错误映射、流式包装
app/                            # 装配：把 Application 的模型/技能/MCP 能力注入 adapters/rpc
main.go                         # 新增 egent serve 子命令：装配后挂 handler，不再起身 TUI
```

分层约束：

- `api/` 是**中立生成包**（只有 protobuf/connect 类型），`ui`、`entry`、`adapters`、
  将来 TUI 的客户端都能引用。要在 `guardrail/layering_test.go` 里登记它：
  不许依赖仓内任何其他包。
- `adapters/rpc` 只依赖 `core/runtime`、`domain`、`pkg/errors`、`api/egent/v1`，
  不依赖 `app`（`app` 反向依赖它，方向与现有装配一致）。
- `connectrpc.com/` 登记到 `externalOwners`，归属 `adapters/rpc`；生成代码在 `api/` 也要
  放行（它引用 `connectrpc.com/connect`）。

代码生成：`buf generate`（buf 自带编译器，不必依赖本机 protoc 版本）+ `protoc-gen-go` +
`protoc-gen-connect-go`，产物入库，`scripts/check-proto.sh` 重新生成并比对，防止生成结果过期。

## 10 分期与验证

| 期 | 内容 | 怎么验证 |
| --- | --- | --- |
| S1 | proto 生成；`SessionService` + `TurnService` 的 unary 方法与 `WatchEvents`（无回放缓冲）；`adapters/rpc` 翻译层；错误映射 | `go test ./adapters/rpc`（内存 Manager）＋ 起 `egent serve` 用 curl 打一遍 |
| S2 | `GoalService` + `SystemService`；MCP 加载中拒绝 `StartTurn`；令牌鉴权；单实例与 `server.json` | curl 带/不带令牌；两个 `egent serve` 抢同一会话 |
| S3 | `client_request_id` 去重；回放缓冲（`since` 真补历史）；心跳实测 | 断连重连脚本；重复请求去重测试 |
| S4 | TUI 接 Connect 客户端，删 in-process 路径 | `go test ./ui/tui`；真实终端 |

每期结束都要能独立演示 —— 不出现「协议全定完但一个方法都跑不起来」的中间态。

## 11 需要你拍板的五件事

1. **服务拆分**：Session / Turn / Goal / System 四个服务，还是并成一个大服务？
2. **`StartTurn` 保持 unary**（客户端"进会话即开流"）还是改成 server-stream（每轮一条流）？
3. **`SessionSummary` 收窄**（列表不带系统指令）是否同意？
4. **JSON 编码细节**：接受 protojson 的 lowerCamelCase 与 64 位整数转字符串（覆盖协议文档那两条）？
5. **`Shutdown` / `ListSkills` / `SelectModel` 是否进 SystemService**（即这些本机能力全部下沉内核）？
