# egent 内核重构交接入口

> 施工期文档。每个领域验收后，将稳定规则并入[整体设计](../architecture.md)，修正引用后移除对应施工文档。业务术语见[通用语言](../../GLOSSARY.md)。

## 接手现状

先核对工作区和 `AGENTS.md`。进度、已完成项与待定项只在[路线图](roadmap.md)的状态表里维护，这里不复述。再按本次任务查阅[子域地图](../domain/subdomain-map.md)、[限界上下文地图](../domain/context-map.md)、[验收证据](evidence.md)和实际调用方。历史证据按当时的代码布局记录，当前覆盖范围以本轮实测为准。

- 根目录按 `server/`、`application/`、`domain/`、`infrastructure/` 分层，`kernel/` 装配服务。见[整体设计](../architecture.md)。
- `egent serve` 仅监听回环地址。客户端只有 Connect 一种实现：TUI、`egent -p` 都经 `client.Connect` 接入，内核已运行时复用连接，未运行时自动启动并等待就绪。协议方法已接线不代表全部业务语义通过验收。
- [ADR 0005](../adr/0005-connectrpc-clients.md) 已确定独立内核，[ADR 0006](../adr/0006-single-kernel-instance.md) 确定一个数据目录一个内核进程，会话租约机制已随之删除。暂缓身份认证，保持仅回环监听。**不将客户端持有权当作身份认证。**

## 收尾顺序

各步的完成情况与证据见[路线图](roadmap.md)，这里只留先后顺序。

1. 对照[目录核对](evidence.md#目录核对)检查新增与删除项是否成套。交付前从候选文件集独立构建，避免本地未跟踪文件掩盖缺失依赖。
2. 按[协作规格](../domain/collaboration.md)、[应用用例](application.md)和[集成验收](integration.md)逐项比对测试断言。已有分项测试的场景只补缺失的组合路径。
3. 按[协议第二稿](../protocol/README.md)补齐本期 RPC 验收。将已稳定的规则并入整体设计，修正引用后再移除施工文档。

## 分派索引

按 [ADR 0007](../adr/0007-agent-conversation.md)，下列八份行为规格归属两个核心子域。编号保留用于对照历史证据。

| 行为规格 | 目标领域包 | 测试 ID | 主要交付与协作点 |
| --- | --- | --- | --- |
| [01 会话管理](../domain/session.md) | `agent` | SES-01…12 | 生命周期、工具引用、单实例与启动恢复；客户端持有权在协议层，INT-02/03 |
| [02 对话历史](../domain/conversation.md) | `conversation` | CONV-01…12 | 消息分段、来源、顺序与追加，INT-01/04/15 |
| [03 轮次编排](../domain/turn.md) | `agent` | TURN-01…18 | 接受、收件箱、清单、收尾与恢复，INT-03…07/10 |
| [04 智能体执行](../domain/agentloop.md) | `agent` | LOOP-01…12 | 步骤、尝试、纠错、终止，INT-09/13 |
| [05 模型上下文管理](../domain/modelcontext.md) | `conversation` | CTX-01…15 | 预算、投影、摘要、锚点恢复，INT-08 |
| [06 工具执行](../domain/tool-execution.md) | `agent` | TOOL-01…12 | 调度、隔离、排序和取消，INT-09/14 |
| [07 多智能体协作](../domain/collaboration.md) | `agent` | COL-01…18 | 委派、父子消息路由、迟到报告、回收，INT-11 |
| [08 目标管理](../domain/goal.md) | `agent` | GOAL-01…17 | 目标规则、权限、版本和续行资格，INT-05/12 |

共 116 条行为场景，另有[应用用例](application.md) APP-01…14、[集成验收](integration.md) INT-01…19、协议 RPC-01…10。按实际断言登记证据，不能用历史统计代替验收。真实终端、供应商、长连接背压、多客户端并发和部署另行验证。

## 主会话如何组织实施

主会话协调跨域接口、写入责任、迁移号、组合根和依赖检查。子 Agent 只改分配到的文件。相同包内的任务按明确文件边界分工。每次交付一个可运行切片，按 [ADR 0001](../adr/0001-agent-kernel-responsibilities.md) 划分业务决策，按 [ADR 0002](../adr/0002-turn-acceptance.md) 保持接受原子性。禁止通过放宽测试或另建共享模型绕开边界。

```text
本次只实现【子域】的【行为切片】，可写文件为【明确路径】，其他文件只读。
读 AGENTS.md、交接入口、相关 ADR、【子域文档】和对应的 APP/INT 行。
核实原始入口和调用方，先为【场景 ID】补行为测试，再实现一个可运行的路径。
按已确认决策更新行为。待决差异向主会话报告，保留兼容路径。
共享接口为【消费方确认的签名】，迁移号与组合根由主会话协调。
交付变更文件、场景 ID 对应的测试函数、命令和结果、未覆盖风险及需主会话接线的事项。
```

先跑受影响包，再执行全仓验证。按改动范围增加并发测试包。

```sh
CGO_ENABLED=0 go test -count=1 ./...
gofmt -l .
go vet ./...
go build ./...
git diff --check
```
