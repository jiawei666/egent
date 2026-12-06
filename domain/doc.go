// Package domain 是 egent 的领域模型与接口：会话、消息分段、轮次、事件、收件箱、
// 模型与工具协议，以及实体仓储接口。
//
// 它保持与具体 SDK、数据库和终端无关：提供商协议差异在 llm 里转换，持久化在
// storage 里实现，界面在 ui 里消费。依赖方向由 guardrail 的 TestImportLayering
// 固定，domain 不允许反向依赖任何实现包。
package domain
