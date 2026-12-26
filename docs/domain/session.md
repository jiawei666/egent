# 会话（Session）

会话（Session）是智能体子域的聚合根，承载跨轮次的工作身份：控制开放与关闭、绑定 `AgentType`、保存工具引用快照、记录工作目录与轮次序号计数，并持有当前 `Goal` 与用量锚。判断一次操作能否开始时分别回答：会话是否开放、当前客户端是否持有它、本会话能否取得轮次名额。

## 领域模型与规则

- `Session` 保存 `ID`、`Title`、`WorkingDir`、`ParentSessionID`、`AgentType`、`ToolRefs`、`InitialInstruction`、`TurnCount`、`ContextAnchor`、`Goal`、`ClosedAt` 与时间戳。
- `IsOpen` 判断 `ClosedAt` 是否为零；`Close` 只记录首次关闭时间，重复关闭保留原值。关闭后仍可读取消息日志，但拒绝新轮次。
- `AgentTypeMain` 与 `AgentTypeSub` 是仅有的两层 Agent 类型；子会话通过 `ParentSessionID` 挂到父会话。
- `ToolRef` 只保存工具名称和类型，`ToolKindFunction` 是当前唯一受支持类型。`RestorableToolRefs` 按快照顺序挑选目录中仍存在的函数工具：重名只取第一次、缺失或类型不支持的出现项跳过，并返回被跳过的引用供调用方告警。
- `SessionSnapshot` 由会话、按序原始消息和 `SessionOccupancy` 组成；`TreeRoot` 在只有主、子两层时最多向上取一层父会话，父会话读取失败则退回当前会话作根。
- 会话最多持有一个 `Goal`，目标状态与额度规则见[目标管理](goal.md)。用量锚记录最近一次真实模型请求覆盖到的消息位置，详见[模型上下文](modelcontext.md)。

## 领域方法与仓储端口

- `Sessions` 是会话聚合暴露给应用层的领域方法，构造时注入 `SessionStore`：`Load`、`List`、`ListChildren`、`Create`、`Close`、`SaveContextAnchor`、`NextTurnSequence` 与 `Persistent`。
- `SessionStore` 由领域包定义、基础设施实现、装配时注入；`NextTurnSequence` 为会话分配单调递增的轮次序号，关闭时间由聚合规则决定后再落库。
- `application/sessions` 的 `Sessions` 组织用例：`CreateSession` 在工具仍在加载时返回 `ErrRuntimeToolsLoading`，要求 Agent 类型已注册，并保存创建时的工具引用快照；创建本身不写消息、不分配轮次、不取得客户端持有权。
- `HoldSession` 只检查会话存在且开放；`LoadSession` 返回原始消息快照；`ListSessionEntries` 过滤已关闭会话并按更新时间倒序返回；`SessionTree` 返回根会话与未关闭的直接子会话；`CloseSession` 先写入关闭时间，再取消本进程内运行中的轮次。
- `RequireSession` 把持久化事实同步到内存缓存；`PrepareSessionAgent` 按保存顺序从当前工具目录重建 Agent，存在工具引用却没有工厂时失败；`Reload` 通过 `VisibleMessages` 组装模型可见历史。

## 跨包协作与装配

- 客户端持有权属于协议层：`server` 的 `SessionControl` 在同一内核的变更入口间共享，按 `Egent-Client-Id` 区分客户端实例，用 `Egent-Session-Control` 保持心跳，`controlTimeout` 为 20 秒；只约束变更，读取与订阅不受限，客户端标识不是认证凭据。
- 同一会话同时只允许一个轮次名额，由 `application/runtime` 的 `State` 在内存中判定；重复启动返回 `ErrRuntimeSessionBusy`。
- 单实例约束来自数据目录锁而非会话聚合；第二个内核进程由 `infrastructure/instancelock` 与 `sqlite.Open` 拒绝，见 [ADR 0006](../adr/0006-single-kernel-instance.md)。
- 装配根 `kernel` 创建 `application.Manager` 与仓储，把 `manager.Sessions` 交给协议层；`server` 只做协议转换和持有权检查。
- 接受轮次时的会话序号、初始输入与目标额度由应用层 `TurnAcceptor` 在一个短事务中写入，见 [ADR 0002](../adr/0002-turn-acceptance.md)、[ADR 0004](../adr/0004-consumer-interfaces.md) 与[子域地图](subdomain-map.md)；节点归属见[限界上下文地图](context-map.md)。

## 会话读取与恢复

- `LoadSession` 同时读取会话元数据与全部原始消息，供界面重绘消息日志；`SessionOccupancy` 只表示占用提示，过时值不能作为授权依据。
- 列表与树只返回尚未关闭的会话项，但根会话即使已关闭也保留；已关闭会话的消息日志仍可按标识读取。
