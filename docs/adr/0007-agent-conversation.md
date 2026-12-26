# 内核采用一个限界上下文和两个核心子域

会话、轮次、推理和对话使用同一套身份与消息语义。原先按 Runtime、Agent Loop、Conversation 和 Model Context 划分边界，把轮次推进拆在两处，又让裁剪历史的代码依赖工具定义。内核改用一个限界上下文，按业务决策划分智能体（Agent）和对话（Conversation）两个核心子域。

## 聚合与依赖

- 智能体有两个主要聚合根。会话（Session）管理跨轮次延续的目标（Goal）。轮次（Turn）管理轮次清单（TurnPlan）、收件箱（Inbox）和推理步骤（Step）。父轮次结束后，协作（Collaboration）仍可把报告投递到父会话。
- `domain/agent` 负责完整模型请求、工具和循环规则，只能单向依赖 `domain/conversation`。对话维护消息原文、模型可见历史、预算、用量锚和压缩检查点。智能体提供非历史部分的预算开销，对话无须理解可执行工具或完整请求。
- 聚合之间用标识符关联。两个子域各由若干 Go 包组成，一级目录按子域划分，二级目录按聚合与内聚的领域能力划分：智能体为 `session`、`turn`、`loop`、`collaboration`、`model`、`tool`，对话为 `message`、`history`、`modelcontext`。会话条目（`turn.SessionEntry`）跟者最近轮次状态归轮次包，会话包不反向依赖轮次包。
- [轮次接受](0002-turn-acceptance.md)仍可在一次短事务中协调目标额度、轮次与初始消息。聚合归属不要求把数据嵌套存放或一次加载全部历史。

## 应用边界

保留[四层结构](0003-kernel-layers.md)和[消费方接口](0004-consumer-interfaces.md)。应用层的 `Sessions`、`Turns`、`Goals`、`Events`、`Collaboration`、`ModelContext` 六个入口继续协调用例、执行资源、中间件、持久化与事件投递。入口数量与聚合数量无关。

本决策确定目标边界。实现与验证进度单独记录在[路线图](../refactoring/roadmap.md)。
