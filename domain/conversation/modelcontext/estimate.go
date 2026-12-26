package modelcontext

import (
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"sync"
	"unicode/utf8"
)

const (
	// messageOverhead 是每条消息在模型协议中的固定估算开销。
	messageOverhead = 4
	// contentPartOverhead 是每个内容分段的固定估算开销。
	contentPartOverhead = 4
	// imagePartCost 是图片分段按视觉输入计算的估算开销。
	imagePartCost = 128
	// documentPartCost 是文档分段按一页视觉或文本输入计算的近似开销。
	documentPartCost = 1024
)

// tokenEstimator 以校准系数估算请求 token，并根据真实用量动态调整比例。
type tokenEstimator struct {
	// mu 保护校准系数，使估计器可被并发请求共享。
	mu sync.RWMutex
	// scale 是根据提供商实际用量学习到的估算倍率。
	scale float64
}

// newTokenEstimator 创建初始倍率为 1 的 token 估计器。
func newTokenEstimator() *tokenEstimator {
	return &tokenEstimator{scale: 1}
}

// estimateMessages 估算一组消息的 token 数。
func (e *tokenEstimator) estimateMessages(messages []convmessage.Message) int {
	return e.scaled(estimateMessagesRaw(messages))
}

// reset 把校准倍率恢复到初始值。
//
// 切换模型后，之前学到的字符与 token 比例不再适用，继续沿用会把预算带偏。
func (e *tokenEstimator) reset() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.scale = 1
}

// observe 根据一次真实请求的估算值和实际输入用量平滑校准倍率。
func (e *tokenEstimator) observe(estimatedInput, actualInput int) {
	if estimatedInput <= 0 || actualInput <= 0 {
		return
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	observedScale := e.scale * float64(actualInput) / float64(estimatedInput)
	nextScale := e.scale*0.75 + observedScale*0.25
	if nextScale < 0.5 {
		nextScale = 0.5
	}
	if nextScale > 2 {
		nextScale = 2
	}
	e.scale = nextScale
}

// scaled 应用当前校准倍率并向上取整。
func (e *tokenEstimator) scaled(raw int) int {
	if raw <= 0 {
		return 0
	}
	e.mu.RLock()
	scale := e.scale
	e.mu.RUnlock()
	return int(float64(raw)*scale + 0.999999)
}

// estimateMessagesRaw 在应用校准倍率前估算消息的原始 token 数。
func estimateMessagesRaw(messages []convmessage.Message) int {
	total := 0
	for _, message := range messages {
		total += messageOverhead
		for _, part := range message.Parts {
			total += estimatePart(part)
		}
	}
	return total
}

// estimatePart 根据分段类型估算单个内容分段的 token 数。
func estimatePart(part convmessage.ContentPart) int {
	switch value := part.(type) {
	case convmessage.TextPart:
		return contentPartOverhead + EstimateText(value.Text)
	case *convmessage.TextPart:
		if value == nil {
			return 0
		}
		return contentPartOverhead + EstimateText(value.Text)
	case convmessage.ToolCallPart:
		return contentPartOverhead +
			EstimateText(value.CallID) +
			EstimateText(value.Name) +
			EstimateText(string(value.Arguments))
	case *convmessage.ToolCallPart:
		if value == nil {
			return 0
		}
		return contentPartOverhead +
			EstimateText(value.CallID) +
			EstimateText(value.Name) +
			EstimateText(string(value.Arguments))
	case convmessage.ToolResultPart:
		return contentPartOverhead +
			EstimateText(value.CallID) +
			EstimateText(value.Content) +
			estimateContentParts(value.ContentParts)
	case *convmessage.ToolResultPart:
		if value == nil {
			return 0
		}
		return contentPartOverhead +
			EstimateText(value.CallID) +
			EstimateText(value.Content) +
			estimateContentParts(value.ContentParts)
	case convmessage.ReasoningPart:
		return contentPartOverhead + estimateReasoningData(value.ProviderData)
	case *convmessage.ReasoningPart:
		if value == nil {
			return 0
		}
		return contentPartOverhead + estimateReasoningData(value.ProviderData)
	case convmessage.WebSearchPart:
		return contentPartOverhead +
			EstimateText(value.Query) +
			EstimateText(value.SourcesText())
	case *convmessage.WebSearchPart:
		if value == nil {
			return 0
		}
		return contentPartOverhead +
			EstimateText(value.Query) +
			EstimateText(value.SourcesText())
	case convmessage.ImagePart, *convmessage.ImagePart:
		return contentPartOverhead + imagePartCost
	case convmessage.DocumentPart:
		return contentPartOverhead +
			documentPartCost +
			EstimateText(value.FileName)
	case *convmessage.DocumentPart:
		if value == nil {
			return 0
		}
		return contentPartOverhead +
			documentPartCost +
			EstimateText(value.FileName)
	default:
		return contentPartOverhead
	}
}

// estimateReasoningData 只估算推理分段回传给提供商的部分。
//
// convmessage.ReasoningPart.Content 是给人看的思考正文，两个适配器都不会把它写进请求：
// OpenAI 只回传 ProviderData 里的 reasoning item，Anthropic 只回传带签名或
// 脱敏数据的 thinking 块。把它算进预算会让推理密集的历史被高估近三成，
// 触发线因此在真实占用远未到 80% 时就命中。
func estimateReasoningData(data []byte) int {
	return EstimateText(string(data))
}

// estimateContentParts 估算嵌套在工具结果中的图片或文档分段。
func estimateContentParts(parts []convmessage.ContentPart) int {
	total := 0
	for _, part := range parts {
		total += estimatePart(part)
	}
	return total
}

// EstimateText 按 ASCII 字符约四分之一 token、非 ASCII 字符一个 token 估算。
func EstimateText(text string) int {
	if text == "" {
		return 0
	}

	ascii := 0
	nonASCII := 0
	for _, value := range text {
		if value < utf8.RuneSelf {
			ascii++
		} else {
			nonASCII++
		}
	}
	return (ascii+3)/4 + nonASCII
}

// EstimateTokens 返回一组消息的静态输入 token 估算。
//
// 估算不含校准：校准是在真实请求后按会话累积的，跨会话复用会失真。展示用途
// 需要这个稳定的静态值，因此单独导出，不复用管理器里的校准器。
func EstimateTokens(messages []convmessage.Message) int {
	return newTokenEstimator().estimateMessages(messages)
}
