# 轮次（Turn）

轮次（Turn）是智能体子域的聚合根，管理一次任务从接受到结算的完整事实：接受凭据、轮次身份、收件箱、轮次清单、终态与事件。轮次接受采用一次短事务，提交成功才成立，见 [ADR 0002](../adr/0002-turn-acceptance.md)。

## 领域模型与规则

- `TurnAcceptance` 携带会话、轮次标识、父轮次、Agent 类型、触发原因、未记录的初始输入、接受时间、`Owner`、`RequestID` 与要消费的 `PendingInputIDs`；`Validate` 校验最小前提，`RequestFingerprint` 为同键重试生成规范化指纹，`UnrecordedInputs` 按消息标识筛掉已记录输入。
- `AcceptedTurn` 是提交成功后的事实：`TurnID`、`TurnSequence`、补齐归属的 `Inputs`、`GoalTurnsStarted` 与 `Replayed`。同键同参重试返回原轮次，不写新事实、不重复扣额度。
- `TurnStatus` 有六种取值：`TurnStatusAccepted`、`TurnStatusRunning`、`TurnStatusCompleted`、`TurnStatusFailed`、`TurnStatusCanceled`、`TurnStatusInterrupted`，`IsTerminal` 判断是否已停止接收输入。`TurnTrigger` 区分 `TurnTriggerInput`、`TurnTriggerGoal` 与 `TurnTriggerDelegated`。
- `TurnRecord` 是已接受的持久化轮次事实，包含序号、父轮次、Agent 类型、触发原因、状态、`GoalTurn`、用量、模型、起止时间与失败原因；`TurnInfo`、`TurnOutcome`、`TurnResult`、`TurnFinish` 描述运行期身份、终态与成功输出；`FinishOutcome` 从终态生成写入事实。
- `Turn` 提供 `NewTurn`、`RestoreTurn`、`Info`、`StartedAt`、`Status`、`Cancel`、`Finish`、`Outcome`；`Cancel` 和 `Finish` 只结算一次，显式取消优先于之后到达的结果或错误。
- `Turn` 还管理本轮收件箱：`Inbox` 返回 `MessageInbox`，`CheckInput` 与 `Enqueue` 只在轮次运行中接收输入；`InboxTarget` 区分 `InboxNextStep` 与 `InboxNextTurn`。`PlanFinish` 在本轮成功后合并两类遗留输入并返回 `FinishAction`：有遗留输入先 `FinishFollowUp`，否则可续行目标走 `FinishGoal`，没有工作时 `FinishIdle`；人类输入始终排在目标续行之前。
- `TurnInfo.CheckDelegation` 只允许主智能体发起一层委派，子代理或已有父轮次的轮次返回 `ErrRuntimeSubagentDepth`。

## 领域方法与持久化端口

- `Turns` 持有 `TurnStore`，提供 `Settle`、`Load`、`List` 与 `FinishOutcome`；`PendingInputs` 持有 `PendingInputStore`，提供 `Append` 与 `List`，待处理输入在投递时落库、接受事务成功时消费。
- `Todos` 持有 `TodoStore`，提供 `Load`、`Replace`、`Clear`；`TurnPlan` 记录当前轮次的 `TodoItem` 列表，`TodoStatus` 取 `TodoPending`、`TodoInProgress`、`TodoDone`，`NormalizeTodos` 拒绝空文本、重复条目和超过一个进行中项，`MaxTodoItems` 是条目上限。
- `SessionEntry` 是会话列表读模型，由轮次包持有会话元数据与本进程内最近轮次状态；清单只对当前轮次有效，新轮次开始时清空。
- 轮次接受事务跨会话、轮次、消息与目标四个聚合，端口留在应用层：`TurnAcceptor` 嵌入 `TurnStore` 并声明 `AcceptTurn` 与 `LookupTurnRequest`，实现位于 `infrastructure/sqlite`。

## 应用层编排

- `application/turns` 的 `Turns` 提供 `StartTurn`、`StartGoalTurn`、`StartTurns`、`Interject`、`CancelTurn`、`TurnRecord`、`TurnRecords`、`Todos`、`ReplaceTodos` 与 `TurnCount`。
- `StartTurn` 先读取并合并待处理输入，检查父轮次存在、会话可用、Agent 类型与工具就绪，再通过 `ReserveSessionTurn` 取得会话名额，调用 `TurnAcceptor` 的 `AcceptTurn` 提交接受，随后启动 Agent、登记 `TurnHandle` 并把事件流交给 `Events` 的 `DrainTurn`。
- `Interject` 把下一步输入交给轮次收件箱，把下一轮输入持久化为待处理输入；`StartTurns` 任一请求失败时取消本批已启动的轮次。
- 成功结算后由 `handleTurnFinished` 按 `PlanFinish` 的结果启动后续轮次，或调用目标用例的 `StartNextTurn`；已接受但启动失败时由 `failAcceptedTurn` 写入失败终态。
- 事件由 `application/events` 的 `SubscribeSession` 与 `DrainTurn` 消费并广播，订阅不回放消息日志；协议层 `server` 的 `TurnService` 只做请求与事件转换，启动使用 `WithoutCancel` 保证客户端断开不取消已接受的轮次。
- 目标续行与遗留输入的最终安排见[目标管理](goal.md)，会话事实见[会话](session.md)，执行步骤见[智能体循环](agentloop.md)。
- 轮次事件定义在 `TurnEventType`，事件流为单消费者；`SessionEvent` 是投递给会话订阅者的投递项，带轮次身份与投递序号。
- `TurnRecord` 与内存 `Turn` 使用同一组 `TurnStatus` 取值，不另造第二套状态枚举。
