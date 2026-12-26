# 智能体循环（Agent Loop）

智能体循环负责推进一个已接受轮次内的推理步骤：每一步发出一次逻辑推理，可包含一次或多次请求尝试与零次或多次工具调用。领域规则在 `domain/agent/loop`，模型、工具、持久化与事件适配在 `application/agent` 的 `ReActAgent`。

## 领域规则

- `Loop` 持有 `StepBudget`、当前步号、阶段、`StepDecision`、待回填的调用标识与累计 `LLMUsage`；`NewLoop` 在目标续行时改用固定预算。`Run` 反复推进 `Step`，直到轮次结算或出错。
- `Step` 是本步模型请求可用的工具定义与运行时提醒；`Inference` 是一次成功推理的输出、停止原因、输出上限与用量；`StepExecution` 是单步外部能力端口：`Infer`、`RecordResponse`、`ExecuteTools`、`StepCompleted`；`StepResult` 只在循环结束时携带 `TurnResult`。
- `ExecuteStep` 按推理、累计用量、接受响应、记录响应、执行工具、接受工具结果的顺序执行；`AcceptResponse` 只接受一次成功响应，`AcceptToolResults` 要求结果数量与顺序匹配本步调用，失败结果同样算反馈。
- `StepBudget` 保存严格递增的步数阈值，末项同时是硬停点；`NewStepBudget` 校验阈值，`ForTurn` 对目标续行切换到 `goalStepBudgetWarnings`（300、400），普通轮次默认使用 `defaultStepBudgetWarnings`（100、250、450、700、1024）；`HardStop`、`IsFinal` 与 `Notice` 决定提醒和硬停。
- `StepDecision` 取 `Finish`、`ExecuteTools`、`Recover`、`FinalAnswer` 与 `Exhausted`；`Decide` 先检查硬停，硬停步只能提交正文或直接失败，其次检查 `NeedsRecovery`。`NeedsRecovery` 覆盖截断、工具参数无法归一化、提供商暂停与未知停因，`RecoveryNotice` 生成要追加的纠错反馈。
- 一次推理的多次请求尝试属于同一步骤；`agentmodel` 的 `MaxAttempts` 为 3，`RetryDelay` 只在错误可重试且尚未产生流式增量时给出退避，纠错则基于新反馈开启新的 `Step`。步骤、尝试与纠错的区分见[通用语言](../../GLOSSARY.md#执行)。

## 应用层执行

- `ReActAgent` 由 `ReActConfig` 构造，`Turn` 在独立协程中执行并返回单消费者 `TurnStream`；`EventStream` 提供 `Recv`、`Collect`、`Close`，`eventWriter` 串行分配事件序号并保证只写入一个终态事件。
- `TurnContext` 保存轮次身份与工作目录、`GoalTurn`、`DirectHuman`；应用层中间件 `Middleware` 可包装 `WrapTurn`、`WrapStep`、`WrapModel` 与 `WrapTool`，`BaseMiddleware` 提供空实现，组合时首个中间件位于最外层。
- `stepExecution` 的 `Infer` 先消费收件箱中的下一步输入并持久化，再注入步数提醒，随后发出 `EventStepStarted`，用 `contextRequest` 构造请求、`prepareContext` 做预算投影与可选压缩，再经 `callStepModel` 调用模型。
- `modelCall` 按 `Streaming` 选择 `Stream` 或 `Generate`；`callModelWithRetry` 在外层执行有限重试并发出 `EventModelRetry`；成功后调用 `ObserveUsage` 校准估算，只有真实输入用量大于零才更新内存用量锚，并发出 `EventModelCompleted`。
- `applyPreparation` 把压缩检查点反映到本轮可见消息并作废内存锚；工具结果与助手消息经 `RecordResponse` 与 `ExecuteTools` 写入消息日志，事件流由轮次应用层消费。
- `toolCall` 从 `TurnContext` 生成 `ToolExecutionContext` 并隔离工具 panic；`executeToolCalls` 按 `Batches` 分批并以 `MaxParallelToolCalls` 限制并发，详见[工具执行](tool-execution.md)。
- 轮次接受、取消与终态结算归[轮次](turn.md)，上下文预算与压缩归[模型上下文](modelcontext.md)，领域边界见 [ADR 0001](../adr/0001-agent-kernel-responsibilities.md) 与 [ADR 0004](../adr/0004-consumer-interfaces.md)。

## 事件、取消与结果

- 轮次事件类型定义在 `domain/agent/turn` 的 `TurnEventType`：`EventTurnStarted`、`EventStepStarted`、`EventModelDelta`、`EventModelRetry`、`EventModelCompleted`、`EventToolStarted`、`EventToolCompleted`、`EventContextCompacted`、`EventContextCompactionFailed`、`EventStepCompleted`、`EventStepFailed`、`EventTurnCompleted`、`EventTurnFailed` 与 `EventInputInjected`。
- 模型流式增量先经 `deltaCoalescer` 合并，再以 `EventModelDelta` 发出；终态事件只写入一次，取消通过 `TurnHandle` 的 `Cancel` 关闭事件流并由上层结算。
- `ReActAgent` 的 `Compact` 复用 `CompactSession` 与 `persistCompaction`，在轮次外压缩消息日志并返回本次检查点；消息日志为空或没有收益时返回空结果。
- 步数硬停并不直接杀死轮次：命中硬停的步骤不再提供工具，若响应含正文则以 `FinalAnswer` 收尾，否则以 `Exhausted` 结束。

## 与相邻领域的衔接

- 步骤内的工具调用按 `Batches` 分批，结果经 `AcceptToolResults` 回到循环；工具执行细节见[工具执行](tool-execution.md)。
- 预算提醒与纠错反馈都作为 `MessageSourceAgent` 的运行时反馈写入消息，不作为人类输入。
