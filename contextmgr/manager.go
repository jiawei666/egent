package contextmgr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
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
	lastLimits domain.ModelLimits
}

// Preparation 是为一次模型调用生成的请求投影结果。
type Preparation struct {
	// Request 是满足上下文预算后的实际模型请求。
	Request domain.LLMRequest
	// Budget 是本次请求使用的完整 token 预算。
	Budget Budget
	// EstimatedInputTokens 是投影后请求的估算输入 token 数。
	EstimatedInputTokens int
	// DroppedMessages 是因预算裁剪而未进入请求的消息数。
	DroppedMessages int
	// TruncatedResults 是被截断的工具结果数量。
	TruncatedResults int
	// TruncatedBytes 是工具结果被截断的字节数。
	TruncatedBytes int
	// Compaction 在请求视图用模型检查点替代旧消息范围时非空。
	Compaction *domain.ContextCompaction
	// CompactionError 报告可选的摘要调用失败。此时确定性投影仍然有效，
	// 调用方可以继续执行轮次。
	CompactionError error
	// Anchor 是本次请求对应的新锚候选：覆盖到当前可见历史的最后一条消息，
	// 用量由调用方在模型响应后用真实 usage 填入。为 nil 表示本次请求不该
	// 更新锚（例如发生了压缩，可见历史已经改变）。
	Anchor *domain.ContextAnchor
}

// ToolAdmission 描述工具结果进入模型历史时的裁剪结果。
type ToolAdmission struct {
	// Result 是实际进入模型请求的工具结果。
	Result domain.ToolResult
	// OriginalBytes 是工具结果原始内容的字节数。
	OriginalBytes int
	// RetainedBytes 是裁剪后保留内容的字节数。
	RetainedBytes int
	// Truncated 表示工具结果是否被截断。
	Truncated bool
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
	call domain.ToolCallPart,
	result domain.ToolResult,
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
	request domain.LLMRequest,
	limits domain.ModelLimits,
	summarizer *LLMSummarizer,
) (Preparation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return m.prepareRequest(ctx, request, limits, summarizer)
}

// CompactSession 主动压缩历史。
//
// 与 PrepareRequestWithCompaction 的入参和摘要逻辑完全一致，区别只在触发
// 条件：自动压缩看窗口阈值，这里不看，只要还有值得压缩的更早历史就压缩。
// 保留多少按历史自身的比例决定（compactRetainRatio），而不是像自动压缩那样
// 按窗口比例保留。
func (m *Manager) CompactSession(
	ctx context.Context,
	request domain.LLMRequest,
	limits domain.ModelLimits,
	summarizer *LLMSummarizer,
) (Preparation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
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
	promptTokens := m.estimator.estimateRequest(
		request.InitialInstruction,
		request.RuntimeContext,
		nil,
		request.Tools,
	)
	request.Messages = messages
	if request.MaxTokens <= 0 {
		request.MaxTokens = budget.OutputReserve
	}
	preparation := Preparation{
		Request:              request,
		Budget:               budget,
		EstimatedInputTokens: promptTokens + m.estimator.estimateMessages(messages),
		TruncatedResults:     truncation.Results,
		TruncatedBytes:       truncation.Bytes,
	}

	keepFrom := compactKeepStart(messages, m.estimator)
	if keepFrom <= 0 {
		return preparation, nil
	}

	dropped := messages[:keepFrom]
	stats := projectionStats{
		InputLimit:           budget.InputLimit,
		TargetInputTokens:    budget.TargetInputTokens,
		EstimatedInputTokens: preparation.EstimatedInputTokens,
		DroppedMessages:      keepFrom,
		DroppedStart:         0,
		DroppedEnd:           keepFrom,
		DroppedTokens:        m.estimator.estimateMessages(dropped),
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
	if err != nil {
		return Preparation{}, err
	}
	if errors.Is(prepared.CompactionError, apperrors.ErrContextCompactNoGain) {
		// 主动压缩没有收益时静默跳过：用户按 /compact 得到的应该是「没有可压缩
		// 的历史」，而不是一条失败。
		prepared.CompactionError = nil
		prepared.Compaction = nil
	}
	return prepared, nil
}

// anchorEnvelope 返回请求信封指纹。
//
// 模型、系统指令或工具集变化都会让上一次的真实用量锚失去意义：同样的历史
// 在新信封下的 token 数不再可比，继续使用会低估或高估输入。
func anchorEnvelope(request domain.LLMRequest) string {
	hash := sha256.New()
	hash.Write([]byte(request.Model))
	hash.Write([]byte{0})
	hash.Write([]byte(request.InitialInstruction))
	hash.Write([]byte{0})
	// 运行时上下文（工作目录、AGENTS.md）会随会话目录变化，也算信封的一部分。
	hash.Write([]byte(request.RuntimeContext))
	if request.WebSearch {
		hash.Write([]byte{0, 1})
	}
	for _, tool := range request.Tools {
		hash.Write([]byte{0})
		hash.Write([]byte(tool.Name))
		hash.Write([]byte{0})
		hash.Write([]byte(tool.Description))
		hash.Write([]byte{0})
		hash.Write(tool.InputSchema)
	}
	return hex.EncodeToString(hash.Sum(nil)[:8])
}

// anchorMessageCount 返回锚覆盖的历史消息条数。
//
// 锚的用量是提供商返回的真实输入量，已经包含系统指令、工具定义和它覆盖的
// 那段历史；锚之后的消息才是需要估算的新增部分。锚无效或请求信封变了时返回
// false，调用方退回全量估算。
func anchorMessageCount(
	anchor domain.ContextAnchor,
	messages []domain.Message,
	envelope string,
) (int, bool) {
	if !anchor.Valid() || anchor.Envelope != envelope {
		return 0, false
	}
	covered := 0
	for covered < len(messages) && messages[covered].Sequence <= anchor.Sequence {
		covered++
	}
	return covered, true
}

// anchorCandidate 返回本次请求对应的新锚候选。
//
// 只记录覆盖位置和信封指纹；用量必须来自提供商返回的真实 usage，因此由
// 调用方在响应回来后填入。可见历史末尾没有持久化序号时无法定位增量，返回 nil。
func anchorCandidate(messages []domain.Message, envelope string) *domain.ContextAnchor {
	if len(messages) == 0 {
		return nil
	}
	last := messages[len(messages)-1].Sequence
	if last <= 0 {
		return nil
	}
	return &domain.ContextAnchor{Sequence: last, Envelope: envelope}
}

// prepareRequest 执行工具结果截断、消息投影和可选的上下文压缩。
func (m *Manager) prepareRequest(
	ctx context.Context,
	request domain.LLMRequest,
	limits domain.ModelLimits,
	summarizer *LLMSummarizer,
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
	promptTokens := m.estimator.estimateRequest(
		request.InitialInstruction,
		request.RuntimeContext,
		nil,
		request.Tools,
	)
	envelope := anchorEnvelope(request)
	// 有真实用量时，系统指令、工具定义和它覆盖的历史都不再估算：只让新增的
	// 消息参与估算，误差不随历史长度放大。
	var actual actualUsage
	if covered, ok := anchorMessageCount(request.ContextAnchor, messages, envelope); ok {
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
		Anchor:               anchorCandidate(request.Messages, envelope),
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

// applyCompaction 把 stats 指定的旧消息摘要成检查点，并重建请求视图。
//
// 自动裁剪和主动压缩共用这段摘要逻辑，只是“丢掉哪一段”的来源不同。
// 轮次内自动压缩会一次裁到保留水位（stats.TrimEnd）：只裁到目标预算会让
// 上下文长期贴着触发线，每次压缩只腾出几个百分点，很快又要重压一次。
func (m *Manager) applyCompaction(
	ctx context.Context,
	preparation Preparation,
	messages []domain.Message,
	stats projectionStats,
	promptTokens int,
	budget Budget,
	limits domain.ModelLimits,
	summarizer *LLMSummarizer,
) (Preparation, error) {
	request := preparation.Request
	if summarizer == nil || stats.DroppedMessages == 0 ||
		stats.DroppedEnd <= stats.DroppedStart {
		return preparation, nil
	}

	keepFrom := stats.DroppedEnd
	droppedTokens := stats.DroppedTokens
	if stats.TrimEnd > keepFrom {
		keepFrom = stats.TrimEnd
		droppedTokens = stats.TrimTokens
	}
	dropped := messages[stats.DroppedStart:keepFrom]
	summary, summarizeErr := summarizer.Summarize(ctx, SummaryRequest{
		Model:              request.Model,
		InitialInstruction: request.InitialInstruction,
		Messages:           cloneContextMessages(dropped),
		MaxTokens:          m.summaryMaxTokens(limits),
	})
	if summarizeErr != nil {
		preparation.CompactionError = summarizeErr
		return preparation, nil
	}

	compactionID := newCompactionID()
	summaryMessage := domain.Message{
		ID:   newCompactionMessageID(),
		Role: domain.RoleUser,
		Source: domain.MessageSource{
			Kind:         domain.MessageSourceCompaction,
			CompactionID: compactionID,
		},
		Parts:     []domain.ContentPart{domain.TextPart{Text: FrameSummary(summary.Text)}},
		CreatedAt: time.Now(),
	}
	afterTokens := m.estimator.estimateMessages([]domain.Message{summaryMessage})
	if afterTokens >= droppedTokens {
		// 摘要不比被替换的历史小，压缩没有收益。
		preparation.CompactionError = fmt.Errorf(
			"%w: summary (%d) is not smaller than the replaced history (%d)",
			apperrors.ErrContextCompactNoGain,
			afterTokens,
			droppedTokens,
		)
		return preparation, nil
	}

	compacted := make([]domain.Message, 0, 1+len(messages)-keepFrom)
	compacted = append(compacted, summaryMessage)
	compacted = append(compacted, messages[keepFrom:]...)
	totalTokens := promptTokens + m.estimator.estimateMessages(compacted)
	if totalTokens > budget.InputLimit {
		// 压缩后仍然放不下，这次压缩没有解决问题。
		preparation.CompactionError = fmt.Errorf(
			"%w: compacted request still exceeds input limit (%d > %d)",
			apperrors.ErrContextCompactNoGain,
			totalTokens,
			budget.InputLimit,
		)
		return preparation, nil
	}

	startSequence, endSequence := droppedSequenceRange(dropped)
	shadowedIDs := make([]string, 0, len(dropped))
	for _, message := range dropped {
		if message.ID != "" {
			shadowedIDs = append(shadowedIDs, message.ID)
		}
	}
	preparation.Request.Messages = compacted
	preparation.EstimatedInputTokens = totalTokens
	preparation.Compaction = &domain.ContextCompaction{
		ID:                 compactionID,
		Summary:            summary.Text,
		SummaryMessage:     summaryMessage,
		ShadowedMessages:   cloneContextMessages(dropped),
		ShadowedMessageIDs: shadowedIDs,
		StartSequence:      startSequence,
		EndSequence:        endSequence,
		BeforeTokens:       droppedTokens,
		AfterTokens:        afterTokens,
		Model:              summary.Model,
		Usage:              summary.Usage,
		CreatedAt:          time.Now(),
	}
	return preparation, nil
}

// summaryMaxTokens 返回不超过主模型输出上限的摘要 token 预算。
func (m *Manager) summaryMaxTokens(limits domain.ModelLimits) int {
	maxTokens := m.config.SummaryMaxTokens
	if maxTokens > limits.MaxOutputTokens {
		maxTokens = limits.MaxOutputTokens
	}
	if maxTokens <= 0 {
		return DefaultSummaryMaxTokens
	}
	return maxTokens
}

// applyLimits 返回本次调用使用的模型限制。
//
// limits 为零时回退到创建 Manager 时的配置。模型能力变化时重置估算校准：
// 上一模型学到的字符与 token 比例对新模型不再适用，留着会把预算带偏。
func (m *Manager) applyLimits(limits domain.ModelLimits) domain.ModelLimits {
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

// droppedSequenceRange 计算被丢弃消息中最小的持久化序号范围。
func droppedSequenceRange(messages []domain.Message) (int64, int64) {
	var start, end int64
	for _, message := range messages {
		if message.Sequence <= 0 {
			continue
		}
		if start == 0 || message.Sequence < start {
			start = message.Sequence
		}
		if message.Sequence > end {
			end = message.Sequence
		}
	}
	return start, end
}

// newCompactionMessageID 生成压缩摘要消息的临时标识。
func newCompactionMessageID() string {
	return fmt.Sprintf("compaction-message-%d", time.Now().UnixNano())
}

// newCompactionID 生成压缩检查点的临时标识。
func newCompactionID() string {
	return fmt.Sprintf("compaction-%d", time.Now().UnixNano())
}

// ObserveUsage 使用提供商报告的真实输入用量校准后续估算。
func (m *Manager) ObserveUsage(estimatedInputTokens int, usage domain.LLMUsage) {
	if m == nil {
		return
	}
	m.estimator.observe(estimatedInputTokens, usage.InputTokens)
}
