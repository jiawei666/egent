# egent 术语导航

egent 内核只有一个限界上下文，智能体与对话两个核心子域共用[通用语言](GLOSSARY.md)。下表按业务问题定位词条与领域说明；新概念先登记到通用语言，再写代码。

| 关注的问题 | 词条入口 | 领域说明 |
| --- | --- | --- |
| 谁在用内核、一个数据目录能有几个内核、谁能改这个会话 | [产品边界与运行](GLOSSARY.md#产品边界与运行) | [内核分层](docs/adr/0003-kernel-layers.md)、[单内核实例](docs/adr/0006-single-kernel-instance.md) |
| 谁在干活：会话、子代理、委派与消息投递 | [智能体与会话](GLOSSARY.md#智能体与会话) | [会话](docs/domain/session.md)、[协作](docs/domain/collaboration.md)、[子域地图](docs/domain/subdomain-map.md) |
| 一轮任务怎么被接受、怎么投递输入、怎么收尾 | [轮次与输入](GLOSSARY.md#轮次与输入) | [轮次](docs/domain/turn.md)、[轮次接受](docs/adr/0002-turn-acceptance.md) |
| 跨轮次的目标与本轮清单 | [目标与清单](GLOSSARY.md#目标与清单) | [目标](docs/domain/goal.md) |
| 一步一步推理、纠错与重试 | [智能体循环](GLOSSARY.md#智能体循环) | [智能体循环](docs/domain/agentloop.md) |
| 模型拿到什么请求、工具怎么定义和调用 | [模型与工具](GLOSSARY.md#模型与工具) | [工具执行](docs/domain/tool-execution.md) |
| 消息怎么保存、模型看得到哪些历史、什么时候压缩 | [对话与上下文](GLOSSARY.md#对话与上下文) | [对话](docs/domain/conversation.md)、[模型上下文](docs/domain/modelcontext.md)、[上下文映射](docs/domain/context-map.md) |

两个主要聚合根都归智能体：会话（`Session`）管理跨轮次的目标（`Goal`），轮次（`Turn`）管理本轮清单（`TurnPlan`）、收件箱（`MessageInbox`）与推理步骤（`Step`）；协作（`Collaboration`）连接不同会话中的轮次。分层、装配根与客户端边界见 [ADR 0003](docs/adr/0003-kernel-layers.md)、[ADR 0007](docs/adr/0007-agent-conversation.md)、[ADR 0010](docs/adr/0010-clients-depend-on-proto-only.md) 和 [ADR 0011](docs/adr/0011-client-and-kernel-directories.md)；整体运行链路见[整体设计](docs/architecture.md)。
