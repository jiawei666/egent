package domain

// ContextAnchor 记录一次真实模型请求已经覆盖到的历史位置和实际用量。
//
// 提供商在每次响应里返回真实输入 token 数，它比本地估算精确得多。把它连同
// 「这次请求覆盖到哪条消息」和「请求信封指纹」一起保存，下一次请求就只需要
// 估算锚之后新增的消息，误差不再随历史长度放大，进程重启也不必重新学倍率。
//
// 零值表示没有可用锚，调用方应退回全量估算。
type ContextAnchor struct {
	// Tokens 是提供商返回的真实输入 token 数，已包含系统指令、工具定义和历史。
	Tokens int
	// Sequence 是该请求覆盖到的最后一条消息的持久化序号。
	Sequence int64
	// Envelope 是请求信封指纹（模型、系统指令、工具集）；指纹不一致时锚失效。
	Envelope string
}

// Valid 报告锚是否可用。
func (a ContextAnchor) Valid() bool {
	return a.Tokens > 0 && a.Envelope != ""
}
