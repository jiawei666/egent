# 内核装配入口移出 entry，服务挂载归 kernel

`entry/` 曾同时放着内核进程入口（`entry/serve`）、协议客户端库（`entry/client`）和两个终端客户端（`entry/tui`、`entry/cli`）。`entry/serve` 是内核那一端的装配根，与终端客户端方向相反；`entry/client` 是共享给 tui 与 cli 的库。同时 `server/handler.go` 里的 `Deps` 与 `NewHandler` 在构造全部协议服务、设置它们的持有权/系统信息字段并注册路由——这是装配职责，不是协议 RPC 实现。

## 决策

- `kernel/` 承接原 `entry/serve/`，是内核进程入口与**唯一装配根**：装配 application、infrastructure、server 与配置，并把 `server/handler.go` 的挂载逻辑吸收进来。`kernel/protocol.go` 的 `handler` 构造 `SessionControl`、各 `*Service`，用 `control.Intercept(turns)` 生成持有权拦截器，再用 `egentv2connect.New*ServiceHandler` 把七个服务挂到 `mux`。
- `server/` 只留协议实现：各 `*Service` 的 RPC 方法、`SessionControl`（持有权状态与拦截器）、错误映射、分页与 attachment 转换。`Deps`、`NewHandler` 删除；服务构造函数改为接收所需依赖（如 `NewSessionService(store, system, control)`、`NewTurnService(runtime, records, messages, system, skillsFor)`、`NewEventService(subscriber, messages, control)`），消费方接口 `SessionStore`、`TurnRuntime`、`TurnRecords`、`MessageSource`、`GoalRuntime`、`ModelContextRuntime`、`EventSubscriber` 导出给装配方。
- `entry/` 保留客户端一侧：`entry/client/` 是协议客户端库（发现或启动内核、Connect、事件流、`ReasonOf`），`entry/tui/` 与 `entry/cli/` 是终端入口，二者依赖 `entry/client/`。客户端目录不反向依赖 `kernel/` 或 `server/`。
- `guardrail/layers_test.go` 的层表：`main → entry/*、kernel、pkg`；`kernel → 全部`；`entry/client → proto/config/pkg`；`entry/tui|cli → entry/client/proto/config/pkg`；`server → application/domain/proto/pkg`；协议客户端越层检查覆盖 `entry/client`、`entry/tui`、`entry/cli`。

## 后果

- 目录按角色清楚：`kernel/`（内核进程与装配）、`server/`（协议实现）、`entry/client/`（协议客户端库）、`entry/tui/`、`entry/cli/`（终端入口）。
- `server/` 不再 import `net/http` 也不构造服务；新增或替换协议服务只改 `kernel/protocol.go` 的挂载。
- 只改包结构与函数签名，无行为变化：`egent serve` 子命令、路由路径、持有权规则与协议语义不变。
