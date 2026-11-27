// Package contextmgr 负责模型上下文预算、历史投影、工具结果裁剪和压缩。
package contextmgr

import (
	"fmt"
	"math"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

const (
	// defaultTriggerRatio 表示模型窗口用量达到 80% 时开始裁剪历史。
	defaultTriggerRatio = 0.80
	// defaultHeadroomRatio 预留模型窗口的 5%，用于吸收 token 估算误差和
	// 请求协议开销。
	defaultHeadroomRatio = 0.05
	// defaultRetainRatio 表示原样保留最近 16% 的模型窗口内容。
	defaultRetainRatio = 0.16
	// defaultToolResultMaxBytes 限制单个工具结果进入模型历史前的最大字节数。
	defaultToolResultMaxBytes = 16 * 1024
)

// Config 配置确定性的上下文准入和请求投影策略。
//
// Model 为必填项，必须准确描述 Agent 使用的模型。各比例字段是策略选择，
// 不能用来定义模型的上下文窗口。
type Config struct {
	// Model 是当前模型的上下文窗口和输出上限。
	Model domain.ModelLimits
	// TriggerRatio 是请求达到目标预算后开始裁剪历史的占用比例。
	TriggerRatio float64
	// HeadroomRatio 是为估算误差和请求协议开销预留的窗口比例。
	HeadroomRatio float64
	// RetainRatio 是裁剪时优先原样保留的最近历史比例。
	RetainRatio float64
	// ToolResultMaxBytes 是单条工具结果允许进入模型上下文的最大字节数。
	ToolResultMaxBytes int
	// SummaryMaxTokens 是压缩摘要请求允许生成的最大 token 数。
	SummaryMaxTokens int
}

// Budget 是一次模型请求的 token 预算。
type Budget struct {
	// ContextWindow 是模型上下文窗口的总 token 数。
	ContextWindow int
	// OutputReserve 是预留给模型输出的 token 数。
	OutputReserve int
	// InputLimit 是输入请求绝不能超过的硬限制。
	InputLimit int
	// TargetInputTokens 是正常裁剪时希望达到的输入 token 目标。
	TargetInputTokens int
	// RetainTokens 是裁剪时优先保留的最近历史 token 数。
	RetainTokens int
	// ToolResultMaxBytes 是单条工具结果进入模型上下文时的字节上限。
	ToolResultMaxBytes int
}

// resolveBudget 根据模型窗口、本次请求的输出上限和上下文策略计算预算。
func resolveBudget(
	model domain.ModelLimits,
	requestedMaxOutputTokens int,
	config Config,
) (Budget, error) {
	if model.ContextWindow <= 0 || model.MaxOutputTokens <= 0 {
		return Budget{}, fmt.Errorf(
			"%w: context window and max output tokens must be positive",
			apperrors.ErrContextInvalidLimits,
		)
	}

	outputReserve := requestedMaxOutputTokens
	if outputReserve <= 0 {
		outputReserve = model.MaxOutputTokens
	}
	if outputReserve > model.MaxOutputTokens {
		return Budget{}, fmt.Errorf(
			"%w: requested output tokens %d exceed model maximum %d",
			apperrors.ErrContextInvalidLimits,
			outputReserve,
			model.MaxOutputTokens,
		)
	}

	inputLimit := model.ContextWindow - outputReserve
	if inputLimit <= 0 {
		return Budget{}, fmt.Errorf(
			"%w: output reserve %d leaves no input budget in %d-token window",
			apperrors.ErrContextInvalidLimits,
			outputReserve,
			model.ContextWindow,
		)
	}

	headroom := int(math.Ceil(float64(model.ContextWindow) * config.HeadroomRatio))
	target := int(math.Floor(float64(model.ContextWindow)*config.TriggerRatio)) - headroom
	if target > inputLimit {
		target = inputLimit
	}
	if target <= 0 {
		return Budget{}, fmt.Errorf(
			"%w: trigger ratio and headroom leave no input target",
			apperrors.ErrContextInvalidLimits,
		)
	}

	retain := int(math.Floor(float64(model.ContextWindow) * config.RetainRatio))
	if retain > target {
		retain = target
	}

	return Budget{
		ContextWindow:      model.ContextWindow,
		OutputReserve:      outputReserve,
		InputLimit:         inputLimit,
		TargetInputTokens:  target,
		RetainTokens:       retain,
		ToolResultMaxBytes: config.ToolResultMaxBytes,
	}, nil
}

// normalizeConfig 校验上下文配置，并在字段取零值时填充默认策略。
func normalizeConfig(config Config) (Config, error) {
	if config.TriggerRatio < 0 || config.TriggerRatio > 1 {
		return Config{}, fmt.Errorf("context: trigger ratio must be in (0, 1]")
	}
	if config.TriggerRatio == 0 {
		config.TriggerRatio = defaultTriggerRatio
	}
	if config.HeadroomRatio < 0 || config.HeadroomRatio >= 1 {
		return Config{}, fmt.Errorf("context: headroom ratio must be in [0, 1)")
	}
	if config.HeadroomRatio == 0 {
		config.HeadroomRatio = defaultHeadroomRatio
	}
	if config.RetainRatio < 0 || config.RetainRatio >= 1 {
		return Config{}, fmt.Errorf("context: retain ratio must be in [0, 1)")
	}
	if config.RetainRatio == 0 {
		config.RetainRatio = defaultRetainRatio
	}
	if config.ToolResultMaxBytes < 0 {
		return Config{}, fmt.Errorf("context: tool result max bytes must not be negative")
	}
	if config.ToolResultMaxBytes == 0 {
		config.ToolResultMaxBytes = defaultToolResultMaxBytes
	}
	if config.SummaryMaxTokens < 0 {
		return Config{}, fmt.Errorf("context: summary max tokens must not be negative")
	}
	if config.SummaryMaxTokens == 0 {
		config.SummaryMaxTokens = DefaultSummaryMaxTokens
	}
	return config, nil
}
