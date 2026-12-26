# 06 工具执行（Tool Execution）

> 施工期文档。本领域验收后把不变量并入[整体设计](../architecture.md)，删除本文，行为证据由测试承载。

## 边界与共识

工具执行规则属于[智能体（Agent）](context-map.md)。输入是[智能体执行](agentloop.md)允许执行的本步有序调用，输出是按原调用顺序排列的成功或失败结果。调度负责查找、并发安全判断、独占、故障隔离和排序。是否纠错、是否收尾由智能体执行决定。

- 按[通用语言](../../GLOSSARY.md#工具)，工具调用（ToolCall）是模型提出的请求，工具结果（ToolResult）是反馈。一次执行（ToolExecution）关联当前调用及其结果。即使同名同参也逐项执行，用 `CallID` 关联。历史重载不能触发执行。
- 智能体管理会话工具引用和调用身份。对话保留原始结果消息，决定模型可见份量。按 [ADR 0002](../adr/0002-turn-acceptance.md)，外部操作在轮次接受事务之外。
- 按 [ADR 0004](../adr/0004-consumer-interfaces.md)，`application/tool` 声明工具调用接口。文件、Shell、MCP 等技术工具由基础设施实现。目标、清单和协作工具应携带来源与权限调用应用用例。`infrastructure/tools/goal.go`、`todo.go` 已改为经运行时用例读写（`*FromTool` 入口按调用方事实判权限），不再直接使用仓储；协作工具在 `application/collaboration/collaboration.go`。

## 现状与调用路径

1. **装配与恢复**　`kernel/tools.go` 的 `newToolRegistries` 组装主、子目录。主目录有目标、清单、启动和回收子智能体等能力，两者都有 `send_message`。同步注册后 `startMCPLoad` 后台补充 MCP。`application/tool/registry.go` 的 `ToolRegistry` 无锁，使用期间保持稳定。`application/sessions/session_agent.go` 由 `buildSessionToolRegistry` 按会话引用顺序恢复，空种类或 `function` 可用，重复、缺失或不支持的引用告警并跳过。`newSessionAgent` 将恢复后的注册表交给工厂。
2. **分组与调度**　`application/agent/react.go` 的 `toolCalls` 按助手分段顺序提取。`executeToolCalls` 同步调用无副作用的 `IsConcurrencySafe(arguments)` 得到安全标记，分批规则由 `domain/agent` 的 `Batches` 给出。只有连续的安全调用可并发。`executeParallelToolCalls` 用信号量限制同时执行数，`MaxParallelToolCalls` 为零默认 10，负值拒绝。整组结束后才执行独占项，独占项返回后才开始后续组。范围限于同一步，组内启动顺序不保证。
3. **执行与身份**　`executeToolCall` 发 `EventToolStarted`，调用经 `WrapTool` 包装的 `toolCall`，再发带结果的 `EventToolCompleted`。中间件可能并发。`ToolExecutionContext` 携带会话、轮次、父轮次、智能体类型、工作目录、目标续行序号和 `DirectHuman`。后者只看起轮时 `NewMessages` 中是否有 `MessageSourceUser`，不随中途插话更新。
4. **交回循环**　并行执行按下标回填。`reActTurn` 把同一步的结果按序合为一条 `RoleTool` 消息，逐段保存 `CallID`、文本、附加分段和 `IsError`。`FileChanges` 只用于观察。`AdmitToolResult` 生成模型可见副本。完整消息追加成功后循环才检查重复，进入下一步。

| 条件 | 实际处理 |
| --- | --- |
| 具体工具策略 | `infrastructure/tools/bash.go` 仅参数解码成功且显式 `parallel: true` 才可并行。`read`、`grep` 可并行，`edit`、`write` 独占。`infrastructure/mcp/tool.go` 仅依据 `readOnlyHint` 放行并发。 |
| 并发判断异常 | 未知工具、无注册表、判断 panic 一律独占。判断 panic 后仍尝试执行该工具。 |
| 执行失败 | 无注册表返回 unavailable，查无名称返回 unknown。`toolCall` 捕获注册表执行期间同一协程的 panic。以上均为 `IsError=true`，与工具主动返回错误一样交给模型，调度不重试，其他调用继续。外层中间件 panic 不在该保护范围。 |
| 结果写入失败 | 工具完成事件可先于失败发生。追加出错或返回消息数不符时发 `EventStepFailed` 并使轮次失败，外部副作用可能已发生。 |
| 取消 | 取消后跳过尚未启动的同批和后续调用，等待已启动工具响应取消，按原顺序限时保存实际结果。无调用执行时不写空消息。 |

## 测试矩阵

TOOL-01…12 曾通过测试，见[验收证据](../refactoring/evidence.md#工具调用调度)。

验证时用通道控制工具进入和释放，以并发峰值和调用记录断言顺序。集成场景使用假模型、真实注册表、事件流和临时 SQLite。

| ID | 层次 | 前置与操作 | 可观察断言 |
| --- | --- | --- | --- |
| TOOL-01 | 领域 | 注册 A、B，尝试注册 nil、空名和重名，改写返回定义的 schema | 三种非法注册均失败，重读定义及引用仍为 A、B，原 schema 不变 |
| TOOL-02 | 领域 | 依次提交安全 A、B，独占 C，安全 D，令 B 先返回 | A、B 能重叠，A 释放前 C 未开始，C 释放前 D 未开始，结果按 A、B、C、D 排列 |
| TOOL-03 | 领域 | 上限 2 投入 5 个安全调用，另测零值与负值 | 同时进入最多 2 个且均完成，零值用 11 个调用验证峰值 10，负值构造失败 |
| TOOL-04 | 领域 | 在两个安全组间插入并发判断 panic、执行正常的工具 | 该项独占并执行一次，结果成功，前后组不跨越该项 |
| TOOL-05 | 领域 | 逐项模拟未知名、执行 panic、主动报错、成功，另测无注册表 | 前三项和无注册表均为错误结果，成功项仍执行一次，结果保持原位 |
| TOOL-06 | 领域 | 同一步给出三个同名同参且 `CallID` 不同的调用 | 三次均执行，结果按三个原标识对应，调度不去重 |
| TOOL-07 | 集成 | 恢复含 B、缺失项、重复 B、非法种类、A 的引用，目录另有 C，历史已有调用 | 工厂收到 B、A，模型定义同序，历史未重新执行。存在引用但无工厂时构造失败 |
| TOOL-08 | 集成 | 用真实 `bash` 工具判断缺省、非法 JSON、显式并行参数，构造有无只读提示的 MCP 工具 | 三次判断依次为独占、独占、可并行。MCP 仅只读提示为真时可并行 |
| TOOL-09 | 集成 | 起轮仅含 `user` 角色的目标消息，随后插入人类消息，另开人类轮次。用工具回显身份 | 前轮插话前后 `DirectHuman` 均假，后轮为真，工作目录、会话和轮次与输入一致 |
| TOOL-10 | 集成 | 两个并行工具逆序完成，一个返回超预算文本和文件变更，另一个返回错误 | 各调用开始早于完成。事件可逆序且带原结果，重载得到一条按调用顺序的完整工具消息，下一请求同序且长文本已裁剪，错误标记保留 |
| TOOL-11 | 集成 | 工具写入可计数的外部记录，令结果追加失败或返回空切片 | 工具完成先于步骤失败和轮次失败，外部记录一次，没有下一模型请求或自动补执行 |
| TOOL-12 | 集成 | 上限 1，首个并发调用阻塞，取消后释放 | 同批排队及后续批次未启动，保存已执行结果。调度前取消不写空消息 |

## 待决

后续模型请求如何处理没有结果的已跳过调用仍需核对。工具已经执行但结果写入失败时，如何对外标识这段执行事实仍需确认。恢复流程应保留历史不重放的约束。业务工具适配器已定：目标与清单在 `infrastructure/tools`、协作在 `application`，均经应用用例写入。
