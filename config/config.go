package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Load loads an optional .env file and then reads the process environment.
// Values already present in the process environment take precedence.
func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("load .env: %w", err)
	}

	provider := Provider(strings.ToLower(env("EGENT_LLM_PROVIDER", "openai")))
	switch provider {
	case ProviderOpenAI, ProviderAnthropic:
	default:
		return Config{}, fmt.Errorf(
			"EGENT_LLM_PROVIDER must be %q or %q",
			ProviderOpenAI,
			ProviderAnthropic,
		)
	}

	model := env("EGENT_LLM_MODEL", "")
	if model == "" {
		return Config{}, fmt.Errorf("EGENT_LLM_MODEL is required")
	}

	maxTokensRaw := env("EGENT_LLM_MAX_TOKENS", "4096")
	maxTokens, err := strconv.Atoi(maxTokensRaw)
	if err != nil || maxTokens <= 0 {
		return Config{}, fmt.Errorf("EGENT_LLM_MAX_TOKENS must be a positive integer")
	}

	timeZone, err := loadTimeZone()
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		TimeZone: timeZone,
		LLM: LLM{
			Provider:  provider,
			Model:     model,
			MaxTokens: maxTokens,
			OpenAI: ProviderConfig{
				APIKey:  env("OPENAI_API_KEY", ""),
				BaseURL: env("OPENAI_BASE_URL", ""),
			},
			Anthropic: ProviderConfig{
				APIKey:  env("ANTHROPIC_API_KEY", ""),
				BaseURL: env("ANTHROPIC_BASE_URL", ""),
			},
		},
		SQLite: SQLite{
			Path: env("EGENT_SQLITE_PATH", "./egent.db"),
		},
		Tools: Tools{
			WorkingDirectory: env("EGENT_WORKDIR", "."),
		},
	}

	switch provider {
	case ProviderOpenAI:
		if cfg.LLM.OpenAI.APIKey == "" {
			return Config{}, fmt.Errorf("OPENAI_API_KEY is required when EGENT_LLM_PROVIDER=openai")
		}
	case ProviderAnthropic:
		if cfg.LLM.Anthropic.APIKey == "" {
			return Config{}, fmt.Errorf("ANTHROPIC_API_KEY is required when EGENT_LLM_PROVIDER=anthropic")
		}
	}

	Default = cfg
	time.Local = cfg.TimeZone.Location
	return cfg, nil
}

func loadTimeZone() (TimeZone, error) {
	name := env("EGENT_TIMEZONE", "")
	if name == "" || strings.EqualFold(name, "local") {
		return TimeZone{
			Name:     time.Local.String(),
			Location: time.Local,
		}, nil
	}

	location, err := time.LoadLocation(name)
	if err != nil {
		return TimeZone{}, fmt.Errorf("EGENT_TIMEZONE is invalid: %w", err)
	}
	return TimeZone{
		Name:     name,
		Location: location,
	}, nil
}

func env(name string, fallback string) string {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	return value
}
