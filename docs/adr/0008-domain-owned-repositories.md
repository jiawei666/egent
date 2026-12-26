# 仓储端口由领域定义，领域方法自己落库

[ADR 0004](0004-consumer-interfaces.md) 让领域对象保持纯值、由应用用例加载后保存。同一条规则因此要跨三处看：
规则在领域包，读写顺序在 `application/`，条件写在 `infrastructure/sqlite/`。领域层贫血，「一种数据一个写入口」
只能靠文档约定，不是结构保证。

## 决策

- 单聚合的写入归领域。读取、应用聚合规则、写回由**领域方法**一次完成，应用层只决定什么时候调用。
- 仓储端口由拥有数据的领域包定义，基础设施实现，装配入口 `kernel/` 注入。端口是领域方法结构体的字段：
  `session.Sessions`（`SessionStore`）、`session.Goals`（`GoalStore`）、`turn.Turns`（`TurnStore`）、
  `turn.Todos`（`TodoStore`）、`turn.PendingInputs`（`PendingInputStore`）、
  `history.Messages`（`MessageStore`）、`modelcontext.Checkpoints`（`CheckpointStore`）。
- 聚合（`Session`、`Turn`、`Goal`、`TurnPlan`、`Message` 等）仍是纯值，只提供聚合内的规则方法，不持有仓储端口。
  应用层用领域方法取聚合（`session.Sessions.Load`），再调聚合规则或领域方法。
- 跨聚合的原子写不搬进领域。[轮次接受](0002-turn-acceptance.md)的轮次序号、轮次记录、未记录输入与目标额度
  仍在一次短事务里提交，端口 `turns.TurnAcceptor` 留在应用层；基础设施的同一个存储类型同时实现两个端口。
- 不新增错误翻译层。领域方法直接返回仓储错误和 `pkg/errors` 哨兵，`ErrStorageGoalStale` 这类语义不变。
- `guardrail/domain_test.go` 继续禁止领域导入基础设施：领域只认自己定义的接口。

## 后果

- 应用用例收缩为参数校验、领域方法调用与跨聚合编排。`application/goals/goal.go` 的 `mutateGoal`、「读 → 规则 → 存」
  的读写顺序都消失，规则与写入在同一处。
- 领域测试改用内存假仓储，不需要数据库；领域方法的正常路径与规则拒绝路径分别验证。
- 「领域对象默认不持有仓储」一句作废，其余消费方接口约束（`application/model.LLM`、`application/tool.Tool`、
  `modelcontext.Summarizer`、`turns.TurnAcceptor`）保持不变。
