// Package ollama adapts a model served by an Ollama server. Ollama speaks the
// OpenAI chat-completions wire protocol, so the service embeds the OpenAI-chat
// implementation and only supplies Ollama-specific configuration.
package ollama

import (
	"net/http"

	"shelley.exe.dev/llm"
	"shelley.exe.dev/llm/oai"
)

// Service is an OpenAI-chat service configured for one Ollama model.
type Service struct {
	*oai.Service
}

var _ llm.Service = (*Service)(nil)

// Config is everything a provider route knows about one Ollama model.
type Config struct {
	// URL is the stored OpenAI-compatible base, which already ends in /v1.
	URL            string
	APIKey         string
	HTTPC          *http.Client
	Model          string
	SupportsImages bool
	MaxTokens      int
}

// New builds the Ollama chat service.
func New(cfg Config) *Service {
	return &Service{Service: &oai.Service{
		ModelURL: cfg.URL,
		APIKey:   cfg.APIKey,
		HTTPC:    cfg.HTTPC,
		Model: oai.Model{
			ModelName:      cfg.Model,
			SupportsImages: cfg.SupportsImages,
		},
		MaxTokens:    cfg.MaxTokens,
		ProviderName: "ollama",
	}}
}
