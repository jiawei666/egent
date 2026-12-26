# 限界上下文地图

内核是一个限界上下文，按 [ADR 0007](../adr/0007-agent-conversation.md) 划分为智能体（Agent）与对话（Conversation）两个核心子域，领域依赖只有 `Agent → Conversation`。长期边界与结构见[整体设计](../architecture.md)，子域职责见[子域地图](subdomain-map.md)，业务概念见[通用语言](../../GLOSSARY.md)。

## 数据所有权与写入入口

| 核心子域 | 业务数据 | 写入入口与规则 |
| --- | --- | --- |
| 智能体（Agent） | 会话聚合、Agent 类型绑定、工具引用、用量锚 | `domain/agent/session` 的 `Sessions` 持有 `SessionStore`，负责会话聚合规则与读写；`Session` 的开放、关闭与目标字段由聚合决定 |
| 智能体（Agent） | 目标、状态与续行额度 | `domain/agent/session` 的 `Goals` 持有 `GoalStore`，用 `Revision` 做乐观并发；额度在 `TurnAcceptor` 的接受事务内核验并扣减 |
| 智能体（Agent） | 轮次记录、收件箱、轮次清单、待处理输入 | `domain/agent/turn` 的 `Turns`、`Todos` 与 `PendingInputs` 提供领域方法；跨聚合的接受事务由应用层 `TurnAcceptor` 提交 |
| 对话（Conversation） | 消息与消息日志 | `domain/conversation/history` 的 `Messages` 持有 `MessageStore`，只追加消息，按会话内序号读取 |
| 对话（Conversation） | 模型可见历史、预算、压缩检查点、用量锚 | `domain/conversation/modelcontext` 的 `Manager` 与 `Checkpoints` 负责投影、裁剪与摘要；检查点单独保存，原始消息不动 |

协作（Collaboration）在智能体子域内协调父子会话与轮次：`application/collaboration` 通过会话与轮次用例创建子会话、投递消息并回收子代理，关系落在 `Session` 的 `ParentSessionID` 与消息来源中。

## 一个轮次如何跨越边界

1. 应用层检查会话开放与工具就绪，经 `ReserveSessionTurn` 取得本进程内的会话名额；`TurnAcceptor` 在一次短事务内提交会话内轮次序号、轮次记录、未记录的初始输入与目标额度，失败整体回滚。
2. 提交后 `ReActAgent` 推进步骤。对话根据原始消息日志、本轮新增内容、检查点与预算生成模型可见历史；智能体构造 `LLMRequest`，通过 `WithHistory` 装入模型可见历史，同时保留系统指令、运行时环境与工具定义。
3. 应用层通过 `ToolRegistry` 与中间件执行模型调用和工具调用；对话只保留消息、工具调用与工具结果，裁剪后的内容只用于推理。执行器决定写哪些消息，追加经 `history.Messages`。
4. 轮次结束时 `turn.Turns` 的 `Settle` 写终态；`Turns` 按 `PlanFinish` 处理遗留输入或目标续行，目标用例经 `Starter` 启动下一轮。会话关闭与客户端持有权分别在会话用例与协议层判断。

## 共享原则

- **轮次**：对话只需要消息所属的轮次标识和序号，不依赖轮次状态转换。
- **消息**：消息日志保存完整工具结果与调用关联，重新加载消息日志不能触发工具执行。
- **角色与来源**：`Role` 决定模型协议角色，`MessageSource` 决定权限与溯源；判断直接人类输入必须看来源。
- **目标与清单**：目标跨轮持续，轮次清单只对当前轮次有效，新轮次清空。
- **唯一写入方**：每类数据只有一个写入口；目标、清单与协作工具经应用用例写入，不绕过所有者直接改数据。读写责任与端口归属见 [ADR 0008](../adr/0008-domain-owned-repositories.md)，用例包划分见 [ADR 0009](../adr/0009-application-use-case-packages.md)。
