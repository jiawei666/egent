# 多智能体协作（Collaboration）

协作（Collaboration）连接父子会话与轮次：主智能体通过委派创建子代理会话与轮次，父子双方通过同一组工具投递消息与回报，并可以等待和回收子代理。领域规则在 `domain/agent/collaboration`，运行编排在 `application/collaboration`。

## 领域规则

- 委派最多一层：`TurnInfo` 的 `CheckDelegation` 拒绝子代理轮次或已有父轮次的轮次，返回 `ErrRuntimeSubagentDepth`。
- `CheckChildClose` 校验调用方必须是目标的父会话所属轮次，且不能操作自己；不满足时返回 `ErrRuntimeSubagentUnauthorized`。
- `IsParentTarget` 把 `parent` 与 `main`（忽略大小写与首尾空白）识别为父会话地址，其余字符串按轮次标识处理。
- `MessageSource` 根据发送轮次、其父轮次与目标轮次生成消息来源：发送轮次的父轮次就是目标时记为 `MessageSourceSubagent`（子代理回报），否则记为 `MessageSourceAgent`；同时写入用于溯源的父、子轮次标识。
- `ClosesAll` 识别 `all`，表示关闭全部子会话；`SubagentEntry` 与 `SubagentCloseResult` 是列出和回收子代理的结果值。
- 回报是发往父会话的消息，来源标为 `MessageSourceSubagent`；即使父轮次已结束，回报仍可投递到父会话。

## 应用层编排

- `Collaboration` 共享内核 `runtime.State`，并注入会话用例与轮次用例；`StartSubagent` 创建 `AgentTypeSub` 子会话（`ParentSessionID` 指向父会话），在子会话中启动带 `ParentTurnID` 的子轮次并立即返回子轮次标识。
- 子会话标题由 `subagentSessionTitle` 从任务提示生成；子轮次的事件与状态沿用普通轮次路径，父子关系由 `runtime.State` 的 `Children` 索引维护。
- `SendMessageTo` 解析 `parent` 或 `main` 为父方向，否则按目标轮次投递；`sendToParent` 在父轮次仍在内存时按父轮次投递，父轮次已结束或进程重启后按父会话投递，`ParentTurnID` 只保留溯源意义。
- `SendMessage` 校验目标会话存在且未关闭，然后经 `deliverToSession` 与 `dispatchToSession` 投递：目标轮次运行中进入收件箱，没有运行轮次时启动新轮次；`SendMu` 串行化“空闲则启动”的判断，避免同一会话并发产生多个后续轮次。
- 消息来源中的父会话关系优先从 `ParentSessionID` 与子会话首条消息的来源记录恢复（`recoverParentTurnID`、`parentSessionIDOf`），不依赖可能已被回收的内存句柄。
- `WaitChildren` 递归等待父轮次的所有后代轮次；`ListSubagents` 返回调用方会话下仍未关闭的子代理；`CloseSubagent` 支持子轮次标识、子会话标识或 `all`，仍有运行中轮次时默认拒绝，`force` 为真才先取消再关闭。
- 关闭子会话只写入 `ClosedAt`，保留只追加的消息日志；进程重启后通过 `resolveSubagentSession` 仍可按子会话标识找回目标。
- 工具入口包括 `SubagentTool`、`SendMessageTool`、`ListSubagentsTool` 与 `CloseSubagentTool`；会话边界见[会话](session.md)，轮次接受与后续启动见[轮次](turn.md)，目标见[目标管理](goal.md)。
- 内核装配时主智能体工具表包含全部协作工具，子代理工具表只保留编码、技能与 `send_message`；见 [ADR 0001](../adr/0001-agent-kernel-responsibilities.md)、[ADR 0002](../adr/0002-turn-acceptance.md) 与[子域地图](subdomain-map.md)。

## 约束与持久化边界

- 子会话不自动关闭，回收由模型显式调用 `close_subagent` 触发；仍有运行中的轮次时拒绝关闭，避免丢掉尚未发出的回报。
- 父子关系只保存为会话与消息事实：`ParentSessionID` 用于会话树与回收归属，消息来源中的父、子轮次标识用于溯源；内存索引只是本进程的加速结构。
- 父子会话共享同一内核实例与数据目录，并发消息投递由 `dispatchToSession` 统一决定是注入当前轮次还是启动后续轮次。
- 进程重启后 `ListSubagents` 仍按会话清单列出子会话；只有本进程存在对应句柄时轮次状态才有值。
