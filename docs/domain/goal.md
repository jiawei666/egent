# 目标管理（Goal Management）

目标（Goal）属于智能体子域中的会话聚合，描述跨轮次持续推进的完成标准；一个会话同时最多有一个当前目标。领域规则在 `domain/agent/session`，首轮启动、目标续行与工具入口由 `application/goals` 编排，轮次结算决定下一步。

## 目标聚合与状态

- `Goal` 保存 `SessionID`、`Objective`、`Status`、`TurnsStarted`、`MaxTurns`、`BlockedReason`、`Revision` 与创建、更新时间；`DefaultGoalMaxTurns` 是默认续行额度（64 轮）。
- `GoalStatus` 有四种状态：`GoalActive` 允许目标续行，`GoalPaused` 暂停并保留额度，`GoalBlocked` 记录阻塞原因等待处理，`GoalCompleted` 表示完成。
- `Session` 的目标方法包括 `SetGoal`、`PauseGoal`、`ResumeGoal`、`EditGoalObjective`、`CompleteGoal`、`BlockGoal` 与 `AcceptGoalTurn`；`Attemptable` 判断目标是否仍值得尝试续行，`BlockAtTurnLimit` 生成额度用尽后的阻塞状态。
- 会话已关闭时 `SetGoal` 与 `AcceptGoalTurn` 被拒绝；活动或暂停目标不能被替换（`ErrRuntimeGoalInProgress`），终态目标可以替换并沿用版本；暂停只允许活动目标；恢复清空阻塞原因但不清零已用额度，已完成或额度用尽的目标不能恢复；阻塞只允许活动目标且必须有非空原因；完成不能重复。
- `AcceptGoalTurn` 只在目标活动且 `TurnsStarted` 小于 `MaxTurns` 时递增 `TurnsStarted` 与 `Revision`；额度恰好用尽的最后一次仍可接受，已经用完返回 `ErrStorageGoalTurnLimit`，由调用方把目标标记为阻塞。额度在轮次接受事务内扣减，提交失败整体回滚。
- 目标只描述完成标准，不保存计划与进度；轮次清单随轮次生效并在新轮次清空，见[轮次](turn.md)。

## 领域方法与仓储端口

- `Goals` 是目标生命周期的领域方法，持有 `GoalStore` 并可选读取 `SessionStore`：`Get`、`Pause`、`Resume`、`EditObjective`、`Complete`、`Block`、`Clear`、`Set`、`DeleteIfUnchanged` 与 `BlockAtLimit`。
- `GoalStore` 定义 `Get`、`Create`、`Update`、`Delete` 与 `DeleteIfRevision`；更新以 `Revision` 做乐观并发校验，成功后递增版本，删除可按版本条件执行。
- `GoalToolRequest` 携带调用方事实：`SessionID`、`DirectHuman` 与 `GoalTurn`；权限由内核按本轮真实输入与来源判断，工具不能自行声明直接人类输入。

## 应用层续行与工具入口

- `application/goals` 的 `Goals` 提供 `Goal`、`PauseGoal`、`ResumeGoal`、`UpdateGoalObjective`、`ClearGoal`、`CreateGoal` 与 `StartNextTurn`，并实现 `CreateGoalFromTool`、`EditGoalObjectiveFromTool`、`CompleteGoalFromTool`、`BlockGoalFromTool`。
- `CreateGoal` 先经领域方法写入目标，再调用 `startGoalTurn` 尝试首轮；会话忙时保留目标等待本轮结束后续行；首轮未被接受时由 `compensateGoalCreate` 按版本删除本次写入的目标，重试才不会看到陈旧目标；已被接受的首轮失败记在轮次记录上。
- `startGoalTurn` 只在 `Attemptable` 为真时为下一轮生成 `goalTurnPrompt` 提示，并通过 `Starter` 的 `StartGoalTurn` 以 `TurnTriggerGoal` 启动轮次；若返回 `ErrStorageGoalTurnLimit`，由 `blockGoalAtLimit` 将目标标记为阻塞。
- `Starter` 是目标用例依赖的轮次启动端口，由 `application/turns` 实现；轮次用例在结算后通过 `Resumable` 与 `PlanFinish` 决定是否调用 `StartNextTurn`。两个用例互相需要时在 `application` 装配阶段用 `SetStarter` 与 `SetGoals` 注入，避免包循环依赖。
- 工具入口分别校验资格：创建与编辑完成标准要求 `DirectHuman`；完成与阻塞要求 `DirectHuman` 或 `GoalTurn` 非零，否则返回 `ErrRuntimeGoalForbidden`；资格不满足时不改变目标。
- `goals` 在退出流程开始后不再目标续行；`application/agent` 以 `DirectHuman` 与 `GoalTurn` 构造工具执行上下文，装配根 `kernel` 只为主智能体注册目标工具。
- 目标状态与轮次接受的关系见 [ADR 0002](../adr/0002-turn-acceptance.md)，会话聚合见[会话](session.md)，子域划分见[子域地图](subdomain-map.md)，业务权限由 [ADR 0001](../adr/0001-agent-kernel-responsibilities.md) 约束，用例端口见 [ADR 0009](../adr/0009-application-use-case-packages.md)。

## 状态转换要点

- 暂停、恢复、阻塞与完成都只改变目标状态，不修改正在运行或已结束的轮次；会话关闭不会删除已保存的目标。
- 阻塞目标保留 `BlockedReason`，恢复时清空原因；完成不自动清空额度，清除目标由 `ClearGoal` 或 `Clear` 完成。
