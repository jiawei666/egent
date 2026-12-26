# 内核装配入口归 kernel，协议实现留 server

`kernel/` 是内核那一端的装配根，`server/` 是它挂载的协议实现，两者职责分开。

## 决策

- `kernel/` 是内核进程入口与**唯一装配根**：装配 application、infrastructure、server 与配置，并把各协议服务挂到同一处理器。`kernel/protocol.go` 的 `handler` 构造 `SessionControl` 与各 `*Service`，用 `control.Intercept(turns)` 生成持有权拦截器，再用 `egentv2connect.New*ServiceHandler` 把七个服务挂到 `mux`。
- `server/` 只做协议实现：各 `*Service` 的 RPC 方法、`SessionControl`（持有权状态与拦截器）、错误映射、分页与 attachment 转换。服务构造函数接收所需依赖（如 `NewSessionService(manager.Sessions, system, control)`），消费方接口（`SessionStore`、`TurnRuntime`、`TurnRecords`、`MessageSource`、`GoalRuntime`、`ModelContextRuntime`、`EventSubscriber`、`SkillExpander`）导出给装配方。`server/` 不 import `net/http`，不构造服务，也不挂载路由。
- `entry/` 只保留客户端一侧：`entry/client/` 是协议客户端库（发现或启动内核、Connect、事件流、`ReasonOf`），`entry/tui/` 与 `entry/cli/` 是终端入口，二者依赖 `entry/client/`。客户端目录不依赖 `kernel/` 或 `server/`。

## 后果

- 目录按角色分开：`kernel/`（内核进程与装配）、`server/`（协议实现）、`entry/client/`（协议客户端库）、`entry/tui/`、`entry/cli/`（终端入口）。
- 新增或替换协议服务只改 `kernel/protocol.go` 的挂载。
