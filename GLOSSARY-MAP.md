# egent 术语导航

egent 内核只有一个限界上下文。两个核心子域共用[通用语言](GLOSSARY.md)，下表按业务问题定位词条。新概念先登记到通用语言，再写代码。

| 核心子域 | 术语入口 | 关注的问题 |
| --- | --- | --- |
| 智能体（Agent） | [会话与协作](GLOSSARY.md#智能体与会话)、[轮次、收件箱与步骤](GLOSSARY.md#执行)、[目标与轮次清单](GLOSSARY.md#目标与计划)、[工具](GLOSSARY.md#工具)、[模型请求](GLOSSARY.md#对话与上下文) | 谁能启动、推进和结束任务？每一步向模型提出什么请求、执行哪些调用？ |
| 对话（Conversation） | [消息、历史、模型可见历史、压缩检查点和用量锚](GLOSSARY.md#对话与上下文) | 实际发生了哪些交互？当前预算下模型能看到哪些历史？ |

两个主要聚合根都归智能体。会话（Session）管理跨轮次的目标（Goal）。轮次（Turn）管理本轮清单（TurnPlan）、收件箱（Inbox）与推理步骤（Step）。协作（Collaboration）连接不同会话中的轮次。

[整体设计](docs/architecture.md)说明智能体如何使用对话提供的模型可见历史。依赖方向见 [ADR 0007](docs/adr/0007-agent-conversation.md)。
