# egent 术语导航

四个限界上下文共用同一份[通用语言](GLOSSARY.md)。下表按业务语义定位词条，[整体设计](docs/architecture.md)说明它们如何协作。新概念先登记到通用语言，再写代码。

| 限界上下文 | 术语入口 | 关注的问题 |
| --- | --- | --- |
| Runtime | [会话、租约与占用](GLOSSARY.md#智能体与会话)、[轮次、轮次接受、收件箱与插话](GLOSSARY.md#执行)、[目标、目标续行额度与轮次清单](GLOSSARY.md#目标与计划) | 当前允许谁在哪个会话启动或继续任务？ |
| Agent Loop | [智能体与委派](GLOSSARY.md#智能体与会话)、[智能体循环、步骤、尝试与纠错](GLOSSARY.md#执行)、[工具调用与并发安全](GLOSSARY.md#工具) | 当前轮次如何推理、行动和结束？ |
| Conversation | [消息与历史](GLOSSARY.md#对话与上下文) | 实际发生了哪些交互？ |
| Model Context | [模型上下文、模型请求、压缩检查点与用量锚](GLOSSARY.md#对话与上下文) | 当前推理能看到哪些信息？ |

Runtime 将一轮执行交给 Agent Loop。两者都可请求 Conversation 追加消息。Model Context 根据历史和本轮新增内容准备推理信息，供 Agent Loop 使用。业务工具经应用用例改变 Runtime 的状态，技术工具直接作用于外部世界。
