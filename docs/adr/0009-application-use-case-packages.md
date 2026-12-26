# 应用层按用例入口分包，共享运行时状态

用例按入口分包，共享状态单独成包，根包只做装配。

## 决策

- 按**六个用例入口**分包，与 `server/` 的服务维度对齐但不等同：`application/sessions`（含 `server/session.go` 与 `server/conversation.go` 的历史读取）、`turns`、`goals`、`events`、`modelcontext`、`collaboration`（只服务模型工具，server 没有对应服务）。`server/system.go`、`server/control.go` 是协议面，留在协议层。
- 共享运行时状态单独成包 `application/runtime`：内核锁、会话缓存、轮次句柄（`runtime.TurnHandle`）、父子索引、启动名额、工具就绪、标识生成与退出状态。根包 `application` 只做 `Manager` 装配与退出排空；根包要引用六个用例包，所以共享状态不能留在根包，否则循环导入。
- 用例包之间只向下依赖：`collaboration → turns → {sessions, events, goals}`，`modelcontext → sessions`，用例包与 `runtime` 再依赖 `agent`、`model`、`tool`。
- 目标与轮次互相需要（目标续行要启动轮次、轮次结算要问目标能否续行）时用端口注入：`goals.Starter` 由 `turns.Turns.StartGoalTurn` 实现，装配时注入，两个包不互相导入。
- 请求类型跟随用例：`sessions.CreateSessionRequest`、`turns.StartTurnRequest`、`turns.InterjectRequest`。轮次接受的事务端口是 `turns.TurnAcceptor`，调用方按用例包导入。

## 后果

- 每个用例的入口都在自己的包内，目录折叠就能看出边界。
- `sessions.Sessions` 里跨用例复用的能力是导出方法（如 `RequireSession`、`SessionMessagesWith`、`ListMessages`、`SaveContextAnchor`），跨用例不直接读私有字段。
