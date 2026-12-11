package observability

import (
	"context"

	"github.com/jiawei666/egent/core/agent"
	"github.com/jiawei666/egent/domain"
)

// tracedLLM 为辅助模型调用增加生成 span。
type tracedLLM struct {
	// generate 是已完成追踪包装的非流式调用函数。
	generate agent.ModelFunc
	// stream 是已完成追踪包装的流式调用函数。
	stream agent.ModelFunc
}

// Generate 执行带追踪包装的非流式模型调用。
func (l *tracedLLM) Generate(
	ctx context.Context,
	request domain.LLMRequest,
) (domain.LLMResponse, error) {
	return l.generate(ctx, request, nil)
}

// Stream 执行带追踪包装的流式模型调用。
func (l *tracedLLM) Stream(
	ctx context.Context,
	request domain.LLMRequest,
	onDelta domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	return l.stream(ctx, request, onDelta)
}

// 编译期检查 tracedLLM 实现领域模型接口。
var _ domain.LLM = (*tracedLLM)(nil)
