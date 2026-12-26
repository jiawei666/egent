# 协议客户端只依赖 proto

`entry/tui`、`entry/cli` 原先经协议客户端库 `entry/client` 拿到领域类型（会话、轮次、消息、工具结果、上下文检查点）、应用请求类型（`sessions.CreateSessionRequest`、`turns.StartTurnRequest`）与 `infrastructure/skills` 解析器。线上格式早就是协议，但客户端代码仍跟着内核领域模型走：领域改字段要改 TUI，TUI 读不到内核错误哨兵之外的失败语义，`entry/client` 也只有一种"把 proto 翻成领域对象"的用法。TUI 因此并不是真正的独立客户端。

## 决策

- `client` 只做内核发现/启动与收发协议消息：方法直接取 proto 生成类型作为入参与返回值，删除 proto ↔ 领域转换层（`convert.go`）。失败语义只保留协议：`client.ReasonOf(err)` 读取 `Failure.reason`，没有详情时按 Connect 错误码归类；不再包内核错误哨兵（`pkg/errors`）。
- `entry/tui` 与 `entry/cli` 只依赖 `proto/egent/v2`、`client`、`config` 与 `pkg/*`，不 import `domain/`、`application/`、`infrastructure/`、`server/`。TUI 的显示、事件处理和输入都直接读 proto 类型与 getter。
- 技能：客户端只提交名称。目录清单来自 `ListSkills` 协议方法，用户输入中的 `/技能名` 用 `pkg/skillmention` 识别后作为 `InputPart.skill_name` 提交，正文与 8KB 上限仍由内核按会话工作目录展开（`catalog.Expand`）。`infrastructure/skills.MentionedSkillMessages` 与本地 `skills.Resolver` 不再被客户端使用。
- 附件：TUI 直接构造和读取 `egentv2.Attachment`（图片预处理仍在 `pkg/imageproc`）。原先跨协议与领域转换的 `proto/attachment` 移到 `server/attachment.go`，`proto/` 只依赖生成代码。
- `server/` 仍是协议实现层：把 proto 请求翻译成领域输入、把结果映射回 proto。`kernel/` 是唯一装配根。
- `guardrail/layers_test.go` 把分层依赖写成检查（`main → entry/*`、`kernel → 全部`、`entry/client → proto/config/pkg`、`entry/tui|cli → entry/client/proto/config/pkg`、`server → application/domain/proto/pkg`、`application → application/domain/pkg`、`domain → domain/pkg`、`infrastructure → infrastructure/application/domain/config/pkg`，叶子 `proto/config/pkg/guardrail`），`Test协议客户端不依赖内核` 单独点名客户端越层。

## 后果

- 新增或修改界面只碰 proto 生成类型与客户端包；内核类型改动不会波及 TUI/CLI。
- 客户端的失败判断按协议原因码（`REASON_NOT_FOUND`、`REASON_SESSION_OCCUPIED` 等），不再依赖内核哨兵。
- 协议的展示面比领域小：`ToolResult` 没有文件改动明细，TUI 的 diff 预览因此删去（旧路径经 `client` 转换时也已经拿不到，`FileChanges` 恒为空）；压缩完成提示改用协议里的前后 token 数，`server` 补齐 `BeforeTokens`/`AfterTokens` 映射，文案去掉协议不携带的被摘要消息条数。
