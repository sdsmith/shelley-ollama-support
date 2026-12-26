package models

import (
	"net/http"

	"shelley.exe.dev/db/generated"
	"shelley.exe.dev/llm"
	"shelley.exe.dev/llm/ant"
	"shelley.exe.dev/llm/gem"
	"shelley.exe.dev/llm/llamacpp"
	"shelley.exe.dev/llm/oai"
	"shelley.exe.dev/llm/ollama"
)

// ServiceConfig is everything that legitimately differs between the places
// that construct an LLM client: built-in catalog models, LLM integrations,
// custom models, and provider connections. NewService is the only place that
// turns one into an llm.Service, so per-protocol defaults cannot drift.
type ServiceConfig struct {
	APIType APIType
	// URL is the full protocol endpoint (see APIEndpoint); "" uses the
	// provider package default.
	URL    string
	APIKey string
	HTTPC  *http.Client

	Model          string // wire model name
	SupportsImages bool
	// OpenAIModel carries catalog metadata for OpenAI-protocol models
	// (verbosity, apply_patch, canonical URL). Model and SupportsImages
	// replace its ModelName and SupportsImages.
	OpenAIModel oai.Model
	// ProviderName is the upstream vendor ("openai", "xai", "fireworks",
	// ...). OpenAI-protocol services key wire quirks and server tools on it.
	ProviderName string
	// ThinkingBinding sends Anthropic drop_block binding controls. Only set
	// it when the backend is known to be first-party Anthropic; the service
	// already enables it for api.anthropic.com.
	ThinkingBinding bool

	MaxTokens        int // 0 uses the models.dev limit or the service default
	ReasoningEffort  string
	ReasoningReplay  oai.ReasoningReplay
	DisableReasoning bool
	// ReasoningLevels are the effort levels a llama.cpp server advertises (its
	// snapshot's reasoning_levels). Only APITypeLlamaCpp consumes them; the
	// adapter prepends ThinkingLevelOff.
	ReasoningLevels []llm.ThinkingLevel
}

// APIEndpoint appends apiType's protocol path to a bare base URL (origin plus
// any non-API prefix). An empty base stays empty so the service default applies.
func APIEndpoint(apiType APIType, baseURL string) string {
	if baseURL == "" {
		return ""
	}
	switch apiType {
	case APITypeAnthropicMessages:
		return baseURL + "/v1/messages"
	case APITypeOpenAIResponses, APITypeOpenAIChat:
		return baseURL + "/v1"
	case APITypeGemini, APITypeGeminiInteractions:
		return baseURL + "/v1beta"
	case APITypeOllama, APITypeLlamaCpp:
		// A stored local-server base already ends in /v1.
		return baseURL
	}
	return baseURL
}

// NewService builds the llm.Service for cfg, or returns nil for an API type
// with no network client.
func NewService(cfg ServiceConfig) llm.Service {
	oaiModel := cfg.OpenAIModel
	oaiModel.ModelName, oaiModel.SupportsImages = cfg.Model, cfg.SupportsImages
	switch cfg.APIType {
	case APITypeAnthropicMessages:
		return &ant.Service{
			URL: cfg.URL, APIKey: cfg.APIKey, HTTPC: cfg.HTTPC,
			Model: cfg.Model, SupportsImages_: cfg.SupportsImages, MaxTokens: cfg.MaxTokens,
			ThinkingLevel: llm.ThinkingLevelMedium, EnableThinkingBinding: cfg.ThinkingBinding,
			DisableReasoning: cfg.DisableReasoning,
		}
	case APITypeOpenAIResponses:
		return &oai.ResponsesService{
			ModelURL: cfg.URL, APIKey: cfg.APIKey, HTTPC: cfg.HTTPC,
			Model: oaiModel, MaxTokens: cfg.MaxTokens, ProviderName: cfg.ProviderName,
			ThinkingLevel: llm.ThinkingLevelMedium, ReasoningEffort: cfg.ReasoningEffort,
			ReasoningReplay: cfg.ReasoningReplay, DisableReasoning: cfg.DisableReasoning,
		}
	case APITypeOpenAIChat:
		return &oai.Service{
			ModelURL: cfg.URL, APIKey: cfg.APIKey, HTTPC: cfg.HTTPC,
			Model: oaiModel, MaxTokens: cfg.MaxTokens, ProviderName: cfg.ProviderName,
			ReasoningEffort: cfg.ReasoningEffort,
			ReasoningReplay: cfg.ReasoningReplay, DisableReasoning: cfg.DisableReasoning,
		}
	case APITypeGemini:
		return &gem.Service{
			URL: cfg.URL, APIKey: cfg.APIKey, HTTPC: cfg.HTTPC,
			Model: cfg.Model, SupportsImages_: cfg.SupportsImages, MaxTokens: cfg.MaxTokens,
			ReasoningEffort: cfg.ReasoningEffort,
		}
	case APITypeGeminiInteractions:
		return &gem.InteractionsService{
			URL: cfg.URL, APIKey: cfg.APIKey, HTTPC: cfg.HTTPC,
			Model: cfg.Model, SupportsImages_: cfg.SupportsImages, MaxTokens: cfg.MaxTokens,
			ReasoningEffort: cfg.ReasoningEffort,
		}
	case APITypeOllama:
		return ollama.New(ollama.Config{
			URL: cfg.URL, APIKey: cfg.APIKey, HTTPC: cfg.HTTPC,
			Model: cfg.Model, SupportsImages: cfg.SupportsImages,
			Thinking: !cfg.DisableReasoning, MaxTokens: cfg.MaxTokens,
		})
	case APITypeLlamaCpp:
		return llamacpp.New(llamacpp.Config{
			URL: cfg.URL, APIKey: cfg.APIKey, HTTPC: cfg.HTTPC,
			Model: cfg.Model, SupportsImages: cfg.SupportsImages,
			Thinking: !cfg.DisableReasoning, MaxTokens: cfg.MaxTokens,
			ReasoningLevels: cfg.ReasoningLevels,
		})
	}
	return nil
}

// customAPITypes maps a stored custom-model provider_type to its protocol.
var customAPITypes = map[string]APIType{
	"anthropic":           APITypeAnthropicMessages,
	"openai":              APITypeOpenAIChat,
	"openai-responses":    APITypeOpenAIResponses,
	"gemini":              APITypeGemini,
	"gemini-interactions": APITypeGeminiInteractions,
	// Ollama provider routes use their own adapter; the single-model API still
	// rejects ollama (see server/custom_models.go).
	"ollama": APITypeOllama,
	// llama.cpp provider routes use their own adapter; the single-model API
	// still rejects it (see server/custom_models.go).
	"llama.cpp": APITypeLlamaCpp,
}

// customServiceConfig is the ServiceConfig for a custom model row. Custom
// endpoints are arbitrary, so ProviderName is the generic "openai" and
// Anthropic thinking binding is left to the service's native-URL detection.
func customServiceConfig(model *generated.Model, httpc *http.Client) (ServiceConfig, bool) {
	apiType, ok := customAPITypes[model.ProviderType]
	return ServiceConfig{
		APIType: apiType, URL: model.Endpoint, APIKey: model.ApiKey, HTTPC: httpc,
		Model:           model.ModelName,
		SupportsImages:  ResolveSupportsImages(model.Endpoint, model.ModelName, model.ImageSupport),
		ProviderName:    "openai",
		MaxTokens:       int(model.MaxTokens),
		ReasoningEffort: model.ReasoningEffort,
		ReasoningReplay: oai.ReasoningReplay(model.ReasoningReplay),
	}, ok
}
