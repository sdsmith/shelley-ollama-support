// Package llamacpp adapts a model served by a llama.cpp llama-server.
// llama-server speaks the OpenAI chat-completions wire protocol, so the
// service embeds the OpenAI-chat implementation and only supplies
// llama.cpp-specific configuration.
package llamacpp

import (
	"net/http"

	"shelley.exe.dev/llm"
	"shelley.exe.dev/llm/oai"
	"shelley.exe.dev/models/modelsdev"
)

// Service is an OpenAI-chat service configured for one llama.cpp model.
type Service struct {
	*oai.Service
}

var _ llm.Service = (*Service)(nil)

// Config is everything a provider route knows about one llama.cpp model.
type Config struct {
	// URL is the stored OpenAI-compatible base, which already ends in /v1.
	URL            string
	APIKey         string
	HTTPC          *http.Client
	Model          string
	SupportsImages bool
	Thinking       bool
	// ReasoningLevels are the effort levels the server advertises (the
	// snapshot's reasoning_levels). New prepends ThinkingLevelOff: off is the
	// absence of reasoning and always available; the server's list never names
	// it, which is expected, not a rejection.
	ReasoningLevels []llm.ThinkingLevel
	MaxTokens       int
}

// New builds the llama.cpp chat service.
func New(cfg Config) *Service {
	service := &oai.Service{
		ModelURL:        cfg.URL,
		APIKey:          cfg.APIKey,
		HTTPC:           cfg.HTTPC,
		Model:           oai.Model{ModelName: cfg.Model, SupportsImages: cfg.SupportsImages},
		MaxTokens:       cfg.MaxTokens,
		ProviderName:    "llama.cpp",
		ReasoningReplay: oai.ReasoningReplayContent,
		StreamUsage:     true,
	}
	if cfg.Thinking {
		levels := append([]llm.ThinkingLevel{llm.ThinkingLevelOff}, cfg.ReasoningLevels...)
		service.SetReasoningOverride(&modelsdev.ReasoningCapabilities{
			Supported: true,
			Levels:    levels,
		})
	} else {
		service.DisableReasoning = true
	}
	return &Service{Service: service}
}
