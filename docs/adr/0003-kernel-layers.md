# 在仓库根目录组织内核四层

内核是共享服务进程。服务装配、客户端连接和业务规则分别有明确的调用者，从仓库根目录直接进入各层。

## 职责与依赖

| 位置 | 职责 |
| --- | --- |
| `kernel/` | 内核进程入口与唯一装配根：装配应用与基础设施，构造协议服务并挂载路由 |
| `entry/client/` | 协议客户端库：发现或启动内核，收发 Connect 消息与事件流 |
| `entry/tui/`、`entry/cli/` | 终端界面与一次性命令客户端 |
| `server/` | 实现 `proto/egent/v2/` 的 Connect handler：转换请求、结果、错误和事件，提供客户端持有权拦截器 |
| `application/` | 编排用例，定义请求、运行中的句柄和仓储端口，协调执行资源、中间件与持久化 |
| `domain/` | 维护[智能体与对话](0007-agent-conversation.md)两个核心子域的业务规则和公开值类型 |
| `infrastructure/` | 实现 SQLite、目录锁、模型供应商、工具、技能发现、工作区、MCP 和观测 |

`server` 调用 `application`，后者使用领域行为。应用和领域都不导入协议、服务端、入口或具体基础设施。接口随[消费方](0004-consumer-interfaces.md)定义：例如[接受轮次](0002-turn-acceptance.md)时，`turns.TurnAcceptor` 由 SQLite 实现，提交后应用层才启动 Agent Loop。

领域包按 [ADR 0007](0007-agent-conversation.md) 单向依赖，`domain/agent/` 使用 `domain/conversation/` 提供的历史与预算能力。`application/agent/` 编排推理、工具调用与检查点写入；`application/model/` 与 `application/tool/` 定义调用端口；技能发现与加载归 `infrastructure/skills/`，协议层与 TUI 各自定义所需接口。应用层按用例分包见 [ADR 0009](0009-application-use-case-packages.md)。

`application` 根包只做装配与生命周期，共享运行时状态归 `application/runtime`。协议客户端（`entry/client/`、`entry/tui/`、`entry/cli/`）只依赖 `proto/`、`config`、`pkg`，见 [ADR 0010](0010-clients-depend-on-proto-only.md) 与 [ADR 0011](0011-client-and-kernel-directories.md)。分层依赖方向由 `guardrail/` 的测试承担。

## 入口与生命周期

`main.go` 分派入口。`kernel/` 负责服务资源、Agent 装配、工具注册、后台 MCP 加载，以及把各协议服务挂到同一处理器。`sqlite.Open` 依次获取目录锁、应用表结构（`Up`）、恢复中断轮次，关闭连接后再释放锁。

`entry/cli/` 与 `entry/tui/` 使用 `entry/client/` 发现或启动共享内核，按协议版本握手。断开客户端不取消已接受的轮次。客户端只收发 `proto/egent/v2/` 生成的消息，附件与领域类型的转换在 `server/`；生成代码由 `scripts/gen-proto.sh` 管理。
