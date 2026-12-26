# 工具执行（Tool Execution）

工具执行负责把模型在一个步骤中提出的工具调用变成有序、受控的执行与结果：领域定义工具描述、结果与并发分批规则，应用层注册表负责查找和调用，`application/agent` 负责步骤内调度、异常隔离与结果排序。

## 领域值对象与规则

- `ToolDefinition` 是提供商无关的工具描述，包含 `Name`、`Description` 与 JSON Schema 形式的 `InputSchema`。
- `ToolResult` 是一次调用的结果，包含 `CallID`、`Content`、`ContentParts`、`IsError` 与 `FileChanges`；`FileChange` 记录路径、`FileChangeKind` 与统一 diff，`FileChangeKind` 取 `FileChangeAdded`、`FileChangeUpdated`、`FileChangeDeleted`。
- `Batches` 把一次步骤中的调用切成执行批次：只有相邻的并发安全调用进入同一批，独占调用各自成批；批次按原调用顺序给出下标区间，调用方据此回填结果，保证模型看到的顺序与提出顺序一致。
- 同名同参调用逐次执行，不因重复而合并或跳过；并发安全判断只依赖工具能力，不在领域分批规则中重复判断。

## 应用层端口与注册表

- `Tool` 是具体工具实现的接口：`Definition` 返回描述，`Execute` 按上下文与 JSON 参数执行，`IsConcurrencySafe` 同步判断本次调用能否并发。
- `ToolExecutionContext` 传递内核身份与权限事实：`TurnID`、`SessionID`、`IsSubagent`、`ParentTurnID`、`WorkingDirectory`、`DirectHuman` 与 `GoalTurn`；依赖运行时的工具据此把子轮次关联到调用方，或把目标操作限定在直接人类轮次。
- `ToolRegistry` 保持注册顺序并提供 `Register`、`Lookup`、`Has`、`Definitions`、`Refs`、`IsConcurrencySafe` 与 `Execute`；重名注册被拒绝，未知工具或并发安全判断出错时按独占处理，执行未知工具返回 `IsError` 结果。
- 注册表没有内部锁：内核在所有同步工具注册完成后才启动 MCP 后台加载，并通过 `ToolReadiness` 在加载期间拒绝创建会话和启动轮次，避免读到半注册的集合。
- 目标、清单与协作工具经应用用例写入：目标工具由 `application/goals` 实现，清单工具由 `application/turns` 实现，子代理、父子消息与回收工具由 `application/collaboration` 实现；工具适配器只解析参数并转换领域类型。

## 步骤内调度与结果持久化

- `ReActAgent` 的 `executeToolCalls` 先对每个调用查询一次并发安全，再用 `Batches` 分批；单调用批次顺序执行，并发批次由 `MaxParallelToolCalls`（默认 `defaultMaxParallelToolCalls`）限制并发数。
- `toolCall` 从 `TurnContext` 构造 `ToolExecutionContext`，调用注册表并隔离工具 panic，把 panic 转换为带原 `CallID` 的错误结果；`executeToolCall` 在开始与结束时发出 `EventToolStarted` 与 `EventToolCompleted`，取消后尚未启动的调用被跳过。
- 结果按调用下标回填，完成顺序不影响模型看到的顺序；`stepExecution` 的 `ExecuteTools` 把完整结果保存为 `RoleTool` 消息并保留每个 `CallID`，下一次推理只使用经 `AdmitToolResult` 裁剪后的副本。
- 工具过程的执行、消息与事件与[智能体循环](agentloop.md)衔接；模型上下文对工具结果的截断规则见[模型上下文](modelcontext.md)。
- 启用的工具集合与顺序在轮次使用期间保持稳定，会话工具引用按创建时的快照恢复；读取消息日志不会重新执行消息日志中的工具调用，相关边界见 [ADR 0004](../adr/0004-consumer-interfaces.md) 与[限界上下文地图](context-map.md)。

## 结果关联与失败表达

- 调用与结果依靠 `CallID` 关联：事件流里的 `ToolCall` 与 `ToolResult`、消息日志里的 `ToolCallPart` 与 `ToolResultPart` 都使用同一标识。
- 工具失败用 `ToolResult` 的 `IsError` 表达，失败结果照常写入消息日志并作为下一步反馈；工具 panic 也被隔离成错误结果，不终止整个进程。
- 工具结果的 `ContentParts` 可携带图片或文档分段；完整内容保存在消息日志中，进入模型上下文前才按字节上限裁剪。
