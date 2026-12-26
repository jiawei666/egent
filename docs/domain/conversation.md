# 对话（Conversation）

对话（Conversation）是内核的另一个核心子域：它管理消息与内容分段、只追加的消息日志、模型可见历史，以及预算、裁剪、压缩检查点和用量锚。领域包位于 `domain/conversation`，执行细节见[模型上下文](modelcontext.md)。

## 消息与来源

- `Message` 是会话中的一条持久化消息，包含 `ID`、`SessionID`、`TurnID`、`TurnSequence`、`StepSeq`、会话内 `Sequence`、`Role`、`Parts`、`Source` 与创建时间。`Role` 取 `RoleSystem`、`RoleUser`、`RoleAssistant`、`RoleTool`，`Valid` 校验角色是否受支持。
- `ContentPart` 是分段统一接口，`PartType` 标识分段类型；实现包括 `TextPart`、`ImagePart`、`DocumentPart`、`ToolCallPart`、`ToolResultPart`、`ReasoningPart` 与 `WebSearchPart`。`WebSearchPart` 的 `SourcesText` 生成便于展示的来源列表。
- `MessageSource` 是宿主侧来源信息，不进入提供商请求线格式：`Kind` 取 `MessageSourceUser`、`MessageSourceAgent`、`MessageSourceSubagent`、`MessageSourceCompaction`、`MessageSourceSkill`、`MessageSourceGoal`，并带父、子轮次、检查点与技能名称。
- 角色与来源分开判断：模型看到的 `user` 角色可能来自目标续行、技能注入、子代理回报或压缩摘要；只有 `MessageSourceUser` 才是直接人类输入，`HasDirectHumanInput` 据此判断本轮是否有人类决定。

## 只追加的消息日志与模型可见历史

- `Messages` 是消息日志的领域方法，持有 `MessageStore`：`Append` 追加一批消息并返回补齐标识与序号后的副本，`List` 按会话内序号读取；`Persistent` 报告是否接入仓储。`MessageStore` 定义 `Append` 与 `List`，消息日志只追加，不删除或改写已有消息。
- `Assign` 为一批输入补齐标识、创建时间和会话内序号，单条消息的序号在首条缺失时从存储读取起点后连续分配。
- `VisibleMessages` 从原始消息和压缩检查点派生模型可见历史：采用创建时间最新的检查点，在其 `StartSequence` 处插入摘要消息，跳过 `EndSequence` 之前的范围，并过滤全部已有检查点的 `ShadowedMessageIDs`；原始 `Message` 不变。
- 检查点由摘要消息、遮蔽范围与统计组成，保存于 `domain/conversation/modelcontext` 的 `Checkpoints`，不覆盖消息日志；其生成与预算规则见[模型上下文](modelcontext.md)。

## 跨包协作

- `application/sessions` 的 `Sessions` 持有 `Messages` 与 `Checkpoints`，用 `loadVisibleMessages` 与 `Reload` 从仓储重建模型可见历史，用 `SessionMessagesWith`、`MergeAcceptedInputs`、`AppendTurnMessages` 与 `RecordTurnResult` 更新内存缓存；`NormalizeMessages` 补齐归属、来源与时间。
- 轮次接受事务把未记录的初始输入与轮次记录一起提交，提交成功后消息日志中才出现这些消息；执行阶段由 `application/agent` 经 `Messages` 的 `Append` 写入助手消息、纠错反馈与工具结果。
- `application/modelcontext` 的 `ModelContext` 提供 `CompactSession` 与 `ContextEstimate`；`application/agent` 的 `prepareContext` 与 `persistCompaction` 在轮次内保存检查点并重新加载模型可见历史。
- 协议层 `server` 的 `ConversationService` 只读：`ListMessages` 调用 `LoadSession` 返回原始消息并按序号分页，不应用压缩；`WatchEvents` 的首帧快照也读取会话事实。
- 装配根 `kernel` 注入消息与检查点仓储；依赖方向为智能体使用对话提供的模型可见历史，对话不依赖智能体，见 [ADR 0007](../adr/0007-agent-conversation.md)、[ADR 0003](../adr/0003-kernel-layers.md) 与[限界上下文地图](context-map.md)。业务术语见[通用语言](../../GLOSSARY.md#对话与上下文)。

## 序号与归属

- `TurnSequence` 标识轮次在会话内的顺序，`Sequence` 标识消息在会话内的顺序，`StepSeq` 标识步骤在轮次内的顺序；它们互不替代，事件序号与投递序号也各自独立。
- 消息标识由 `NormalizeMessages` 或 `Assign` 补齐，来源缺省只在 `RoleUser` 时记为 `MessageSourceUser`；补齐不改变已有角色、分段与来源。
- 消息日志写入只经 `Messages` 的 `Append`，返回数量与输入不一致时视为仓储错误；`MessageStore` 的读取按会话内序号返回，不受压缩投影影响。
