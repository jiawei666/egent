// Package modelcontext 维护模型上下文：预算、估算、裁剪、压缩与用量锚。
package modelcontext

import (
	"context"
	"fmt"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"sync"
)

// Manager 对模型请求和工具结果应用感知模型窗口的 token 预算。
//
// 一个 Manager 可以安全地被多个并发工具调用共享；模型窗口按每次调用传入，
// 因此运行时切换模型不需要重建 Manager。
type Manager struct {
	// config 是已校验并补全默认值的上下文策略。
	config Config
	// estimator 是带动态校准的内部 token 估计器。
	estimator *tokenEstimator
	// limitsMu 保护 lastLimits 的读写。
	limitsMu sync.Mutex
	// lastLimits 是最近一次请求使用的模型限制。
	lastLimits ModelLimits
}

// NewManager 校验模型相关的上下文配置并创建管理器。
func NewManager(config Config) (*Manager, error) {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return nil, err
	}
	if _, err := resolveBudget(normalized.Model, normalized.Model.MaxOutputTokens, normalized); err != nil {
		return nil, err
	}
	return &Manager{
		config:    normalized,
		estimator: newTokenEstimator(),
	}, nil
}

// AdmitToolResult 在工具结果进入模型历史前限制其大小。
//
// 调用方仍可向观察者发送原始结果，这里只约束模型请求视图。
func (m *Manager) AdmitToolResult(
	call convmessage.ToolCallPart,
	result convmessage.ToolResultPart,
) ToolAdmission {
	originalBytes := len(result.Content)
	admission := ToolAdmission{
		Result:        result,
		OriginalBytes: originalBytes,
		RetainedBytes: originalBytes,
	}
	content, truncated, _ := truncateText(
		result.Content,
		m.config.ToolResultMaxBytes,
		call.Name,
	)
	if !truncated {
		return admission
	}
	admission.Result.Content = content
	admission.RetainedBytes = len(content)
	admission.Truncated = true
	admission.OriginalBytes = originalBytes
	return admission
}

// PrepareRequestWithCompaction 为一次模型调用生成受预算约束的请求视图，
// 并在需要时摘要被移除的历史。
//
// limits 是本次调用所用模型的窗口和输出上限；零值时回退到创建 Manager 时的
// 配置。输入消息会被复制而不会原地修改；请求的 MaxTokens 为零时使用模型
// 最大输出 token 作为保守预留。
func (m *Manager) PrepareRequestWithCompaction(
	ctx context.Context,
	request HistoryRequest,
	limits ModelLimits,
	summarizer Summarizer,
) (Preparation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return m.prepareRequest(ctx, request, limits, summarizer)
}

// prepareRequest 执行工具结果截断、消息投影和可选的上下文压缩。
func (m *Manager) prepareRequest(
	ctx context.Context,
	request HistoryRequest,
	limits ModelLimits,
	summarizer Summarizer,
) (Preparation, error) {
	if m == nil {
		return Preparation{}, fmt.Errorf("context: manager is nil")
	}
	limits = m.applyLimits(limits)
	budget, err := resolveBudget(limits, request.MaxTokens, m.config)
	if err != nil {
		return Preparation{}, err
	}

	messages, truncation := truncateToolResults(
		request.Messages,
		budget.ToolResultMaxBytes,
	)
	// promptTokens 是系统指令、运行时上下文和工具定义本身的估算量。
	promptTokens := m.estimator.scaled(request.PromptTokens)
	envelope := request.Envelope
	// 有真实用量时，系统指令、工具定义和它覆盖的历史都不再估算：只让新增的
	// 消息参与估算，误差不随历史长度放大。
	var actual actualUsage
	if covered, ok := CoveredMessageCount(request.ContextAnchor, messages, envelope); ok {
		actual = actualUsage{
			tokens:          request.ContextAnchor.Tokens,
			coveredMessages: covered,
		}
	}
	// 把完整历史投射成预算范围内的历史，返回投射后的历史和投射过程中丢弃的消息数。
	projected, stats, err := projectMessages(
		messages,
		promptTokens,
		actual,
		budget,
		m.estimator,
	)
	if err != nil {
		return Preparation{}, err
	}

	request.Messages = projected
	if request.MaxTokens <= 0 {
		request.MaxTokens = budget.OutputReserve
	}
	preparation := Preparation{
		Request:              request,
		Budget:               budget,
		EstimatedInputTokens: stats.EstimatedInputTokens,
		DroppedMessages:      stats.DroppedMessages,
		TruncatedResults:     truncation.Results,
		TruncatedBytes:       truncation.Bytes,
		Anchor:               AnchorCandidate(request.Messages, envelope),
	}
	prepared, err := m.applyCompaction(
		ctx,
		preparation,
		messages,
		stats,
		promptTokens,
		budget,
		limits,
		summarizer,
	)
	if prepared.Compaction != nil {
		// 摘要替换了可见历史，旧锚对应的内容已经不完整。
		prepared.Anchor = nil
	}
	return prepared, nil
}

// applyLimits 返回本次调用使用的模型限制。
//
// limits 为零时回退到创建 Manager 时的配置。模型能力变化时重置估算校准：
// 上一模型学到的字符与 token 比例对新模型不再适用，留着会把预算带偏。
func (m *Manager) applyLimits(limits ModelLimits) ModelLimits {
	effective := limits
	if effective.ContextWindow <= 0 || effective.MaxOutputTokens <= 0 {
		effective = m.config.Model
	}

	m.limitsMu.Lock()
	changed := m.lastLimits != effective
	m.lastLimits = effective
	m.limitsMu.Unlock()
	if changed && m.estimator != nil {
		m.estimator.reset()
	}
	return effective
}

// ObserveUsage 使用提供商报告的真实输入用量校准后续估算。
func (m *Manager) ObserveUsage(estimatedInputTokens int, usage LLMUsage) {
	if m == nil {
		return
	}
	m.estimator.observe(estimatedInputTokens, usage.InputTokens)
}
