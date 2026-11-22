package llm

import (
	"fmt"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/domain"
)

// New creates the provider selected by config.Default.LLM.Provider.
func New() (domain.LLM, error) {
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
