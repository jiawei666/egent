# 协议客户端只依赖 proto

`entry/tui` 与 `entry/cli` 通过协议客户端库 `entry/client` 与内核通信，线上格式就是协议本身：界面展示、事件处理与输入都直接读 `proto/egent/v2` 的类型和 getter。

## 决策

- `entry/client` 只做内核发现/启动与收发协议消息：方法直接取 proto 生成类型作为入参与返回值，不做 proto ↔ 领域转换。失败语义只有协议：`client.ReasonOf(err)` 读取 `Failure.reason`，没有详情时按 Connect 错误码归类；客户端不引用内核错误哨兵（`pkg/errors`）。
- `entry/tui` 与 `entry/cli` 只依赖 `proto/egent/v2`、`entry/client`、`config` 与 `pkg/*`，不 import `domain/`、`application/`、`infrastructure/`、`server/`。
- 技能：客户端只提交名称。目录清单来自 `ListSkills` 协议方法，用户输入中的 `/技能名` 用 `pkg/skillmention` 识别后作为 `InputPart.skill_name` 提交，正文与 8KB 上限由内核按会话工作目录展开（`catalog.Expand`）。
- 附件：TUI 直接构造和读取 `egentv2.Attachment`（图片预处理在 `pkg/imageproc`）。附件与领域类型之间的转换在 `server/`，`proto/` 只依赖生成代码。
- 文件改动走协议：`ToolResult.file_changes` 由 `server/event.go` 从工具结果映射，TUI 在 `entry/tui/diff.go` 渲染统一 diff。历史消息里的结果只带模型可见内容，不带 `file_changes`（`server/conversation.go`）。
- `server/` 是协议实现层：把 proto 请求翻译成领域输入、把结果映射回 proto。`kernel/` 是唯一装配根。

## 后果

- 新增或修改界面只碰 proto 生成类型与客户端包；内核类型改动不会波及 TUI/CLI。
- 客户端的失败判断按协议原因码（`REASON_NOT_FOUND`、`REASON_SESSION_OCCUPIED` 等），不依赖内核哨兵。
- 压缩完成提示用协议里的前后 token 数（`proto/egent/v2/model_context.proto` 的 `before_tokens`/`after_tokens`，由 `server/model_context.go` 映射），不携带被摘要消息条数。
