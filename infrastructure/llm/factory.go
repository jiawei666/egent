// Package llm 提供 OpenAI 与 Anthropic 的领域模型适配器。
package llm

import (
	"fmt"

	"github.com/jiawei666/egent/application/model"
	"github.com/jiawei666/egent/config"
)

// New 根据 config.Default.LLM.Provider 创建对应提供商客户端。
func New() (model.LLM, error) {
	switch config.Default.LLM.Provider {
	case config.ProviderOpenAI:
		return NewOpenAI()
	case config.ProviderAnthropic:
		return NewAnthropic()
	default:
		return nil, fmt.Errorf(
			"unsupported LLM provider %q: call config.Load first",
			config.Default.LLM.Provider,
		)
	}
}
