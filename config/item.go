package config

import (
	"time"
)

type Provider string

const (
	ProviderOpenAI    Provider = "openai"
	ProviderAnthropic Provider = "anthropic"
)

type Config struct {
	TimeZone TimeZone
	LLM      LLM
	SQLite   SQLite
	Tools    Tools
}

// Default is populated once by Load and can be referenced throughout the app.
var Default Config

type TimeZone struct {
	Name     string
	Location *time.Location
}

type LLM struct {
	Provider  Provider
	Model     string
	MaxTokens int
	OpenAI    ProviderConfig
	Anthropic ProviderConfig
}

type ProviderConfig struct {
	APIKey  string
	BaseURL string
}

type SQLite struct {
	Path string
}

type Tools struct {
	WorkingDirectory string
}
