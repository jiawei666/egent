# 模型上下文（Model Context）

模型上下文是对话子域的职责：在模型窗口内决定一次推理能看到的模型可见历史，管理预算、裁剪、上下文压缩与用量锚。它不修改只追加的消息日志，也不执行工具；提供商协议转换属于基础设施。

## 预算与估算

- `ModelLimits` 描述模型能力：`ContextWindow` 与 `MaxOutputTokens`；`Config` 保存触发比例、余量比例、保留比例、单条工具结果字节上限与摘要输出上限，`normalizeConfig` 补全默认策略。
- `Budget` 由 `resolveBudget` 计算：输出预留取请求输出上限或模型上限，输入硬限为窗口减输出预留，目标为触发比例乘窗口向下取整再减向上取整的余量并封顶到输入硬限，保留量按窗口比例计算且不超过目标；模型限制无效时返回 `ErrContextInvalidLimits`。
- `tokenEstimator` 估算消息与分段，`EstimateText` 按 ASCII 四分之一、非 ASCII 一个 token 估算，`EstimateTokens` 提供不带校准的静态估算。`ReasoningPart` 只估算会回传提供商的 `ProviderData`，不估算给人看的正文。
- `Manager` 的 `applyLimits` 在模型限制变化时重置估算校准，`ObserveUsage` 用真实用量平滑校准；`AdmitToolResult` 按字节上限裁剪工具结果副本并返回 `ToolAdmission`，不改原始结果。

## 请求投影与压缩

- `HistoryRequest` 只携带模型可见历史投影需要的输入：模型、基础指令、消息、输出上限、`ContextAnchor`、非消息部分的 `PromptTokens` 与信封指纹 `Envelope`。`LLMRequest` 的 `HistoryRequest` 构造它，`WithHistory` 把投影结果装回完整请求。
- `Manager` 的 `PrepareRequestWithCompaction` 返回 `Preparation`：投影后的 `Request`、`Budget`、估算输入量、丢弃消息数、截断统计、可选 `Compaction`、`CompactionError` 与锚候选 `Anchor`。
- `truncateToolResults` 处理消息副本；`groupMessages` 把工具调用及连续工具结果合并为不可拆分单元；`projectMessages` 从旧到新丢弃整组，至少保留最新组，最新组仍放不下时返回 `ErrContextBudgetExceeded`。
- `ContextCompaction` 记录摘要消息、遮蔽范围与统计；摘要消息占用被替代范围的起始序号，使用 `RoleUser` 角色和 `MessageSourceCompaction` 来源，`FrameSummary`、`CheckpointPreamble`、`CompactionInstruction` 固定摘要格式。`applyCompaction` 在摘要不小于被替换的消息、压缩后仍超输入硬限或摘要调用失败时保留确定性投影并设置 `CompactionError`；无收益返回 `ErrContextCompactNoGain`。
- 自动压缩在超过目标且确实丢弃消息后触发，并一次裁到保留水位；`CompactSession` 用于轮次外主动压缩，不看窗口阈值，按消息日志自身的保留比例 `compactRetainRatio`（两成）与最小可压量 `compactMinDropTokens` 判断收益，无收益静默返回。
- `Summarizer` 的 `Summarize` 接收 `SummaryRequest` 并返回 `SummaryResult`；摘要消息与范围经 `Checkpoints` 追加到 `CheckpointStore`，原始消息不动。
- `ContextAnchor` 记录真实输入 `Tokens`、覆盖到的最后序号 `Sequence` 与请求信封 `Envelope`；`CoveredMessageCount` 只把已持久化、序号为正且不晚于锚位置的消息算作被覆盖，`AnchorCandidate` 只产生候选，`Valid` 判断可用性。锚覆盖的请求在 `Checkpoints` 与 `Session` 的 `ContextAnchor` 中恢复，发生压缩后旧锚作废。

## 模型可见历史与跨包协作

- `VisibleMessages` 只用创建时间最新的检查点插入摘要，跳过其 `StartSequence` 到 `EndSequence` 的范围，并过滤所有已有检查点的 `ShadowedMessageIDs` 并集；没有检查点时按原顺序返回。
- `application/agent` 的 `prepareContext` 与 `persistCompaction` 在轮次内把投影、摘要与检查点写入串起来，`LLMSummarizer` 实现 `Summarizer` 并拒绝被截断或空白的摘要；`Compact` 复用同一路径。
- `application/modelcontext` 的 `ModelContext` 提供 `CompactSession` 与 `ContextEstimate`：会话有运行中轮次时返回 `ErrRuntimeSessionBusy`，压缩成功后重新加载模型可见历史，估算按模型可见历史计算。
- `application/sessions` 的 `ListMessages` 与 `ListCheckpoints` 提供原始消息日志与检查点读取；`Checkpoints` 持有 `CheckpointStore`，由装配根 `kernel` 注入，基础策略来自 `Config`。
- 对话与消息日志见[对话](conversation.md)，数据所有权见[限界上下文地图](context-map.md)，概念定义见[通用语言](../../GLOSSARY.md#对话与上下文)，消费方接口按 [ADR 0004](../adr/0004-consumer-interfaces.md)。

## 限制与失败

- 配置与模型限制在 `Manager` 构造与每次调用时校验，比例或字节上限非法返回 `ErrContextInvalidLimits`；压缩失败不改变原始消息日志。
- 估算器按模型分别校准，切换模型后下一次调用会重置倍率；`EstimateTokens` 不参与校准，只用于展示。
