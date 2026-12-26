package models

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"shelley.exe.dev/db"
	"shelley.exe.dev/db/generated"
	"shelley.exe.dev/llm"
	"shelley.exe.dev/models/modelsdev"
)

// ollamaOutputCap is the output request for Ollama routes whose model the
// models.dev catalog does not know exactly (all local endpoints, and unknown
// cloud models). A known snapshot context lowers it; an exact catalog match
// lifts it.
const ollamaOutputCap = 32768

func ProviderModelEligible(endpoint, upstreamID string) bool {
	if known, ok := modelsdev.LookupProviderModel(endpoint, upstreamID); ok {
		return known.Chat
	}
	for _, model := range All() {
		if model.ID == upstreamID || model.APIModelName == upstreamID {
			return true
		}
	}
	return false
}

// reportsOwnMetadata lists the provider types whose upstream reports its own
// model metadata, so capabilities come from the connection snapshot, never
// from models.dev.
func reportsOwnMetadata(providerType string) bool {
	return providerType == "ollama" || providerType == "llama.cpp"
}

func ProviderRouteID(providerID, upstreamID string) string {
	return "provider:" + base64.RawURLEncoding.EncodeToString([]byte(providerID)) + ":" + base64.RawURLEncoding.EncodeToString([]byte(upstreamID))
}

func ParseProviderRouteID(id string) (providerID, upstreamID string, ok bool) {
	parts := strings.Split(id, ":")
	if len(parts) != 3 || parts[0] != "provider" {
		return "", "", false
	}
	provider, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(provider) == 0 {
		return "", "", false
	}
	upstream, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(upstream) == 0 {
		return "", "", false
	}
	return string(provider), string(upstream), true
}

// RefreshProviders loads the persisted snapshots; it never contacts a provider.
func (m *Manager) RefreshProviders() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.db == nil {
		return errors.New("provider storage is unavailable")
	}
	rows, err := m.db.GetModelProviders(context.Background())
	if err != nil {
		return err
	}
	fresh := make(map[string]serviceEntry)
	var order []string
	for _, row := range rows {
		for _, model := range row.Models {
			entry, err := m.providerEntry(row, model.ID)
			if err != nil {
				return err
			}
			fresh[entry.modelID] = entry
			order = append(order, entry.modelID)
		}
	}
	previous := append([]string(nil), m.modelOrder...)
	kept := m.modelOrder[:0]
	for _, id := range m.modelOrder {
		if sourceID := m.services[id].sourceID; sourceID != "" && !strings.HasPrefix(sourceID, chatGPTPlanPrefix) {
			delete(m.services, id)
		} else {
			kept = append(kept, id)
		}
	}
	m.modelOrder = append(kept, order...)
	for id, entry := range fresh {
		m.services[id] = entry
	}
	m.providersEnabled = true
	m.preserveProviderOrder(previous)
	return nil
}

func (m *Manager) preserveProviderOrder(previous []string) {
	remaining := make(map[string]bool, len(m.modelOrder))
	for _, id := range m.modelOrder {
		remaining[id] = true
	}
	order := make([]string, 0, len(m.modelOrder))
	for _, id := range previous {
		if remaining[id] {
			order = append(order, id)
			delete(remaining, id)
		}
	}
	for _, id := range m.modelOrder {
		if remaining[id] {
			order = append(order, id)
			delete(remaining, id)
		}
	}
	m.modelOrder = order
}

// Listed routes use the registry; unlisted provider routes still resolve their saved connection.
func (m *Manager) lookupService(id string) (serviceEntry, error) {
	m.mu.RLock()
	entry, ok := m.services[id]
	m.mu.RUnlock()
	if ok {
		return entry, nil
	}
	return m.resolveProviderService(id)
}

func (m *Manager) resolveProviderService(id string) (serviceEntry, error) {
	m.mu.RLock()
	enabled := m.providersEnabled
	m.mu.RUnlock()
	source, wire, valid := ParseProviderRouteID(id)
	if !valid || !enabled || m.db == nil {
		return serviceEntry{}, fmt.Errorf("unsupported model: %s", id)
	}
	row, err := m.db.GetModelProvider(context.Background(), source)
	if errors.Is(err, sql.ErrNoRows) {
		return serviceEntry{}, fmt.Errorf("model %s belongs to a removed provider connection", id)
	}
	if err != nil {
		return serviceEntry{}, err
	}
	return m.providerEntry(*row, wire)
}

func (m *Manager) providerEntry(row db.ModelProvider, wire string) (serviceEntry, error) {
	model := generated.Model{
		ModelID: ProviderRouteID(row.ProviderID, wire), ModelName: wire,
		DisplayName: wire, ProviderType: row.ProviderType, Endpoint: row.Endpoint, ApiKey: row.APIKey,
		MaxTokens: 8192, ImageSupport: "no", ReasoningSupport: "no",
	}
	var snapshot *db.ProviderModel
	for i := range row.Models {
		if row.Models[i].ID == wire {
			snapshot = &row.Models[i]
			if snapshot.Name != "" {
				model.DisplayName = snapshot.Name
			}
			break
		}
	}
	known, exact := modelsdev.LookupProviderModel(row.Endpoint, wire)
	if exact {
		if known.Images {
			model.ImageSupport = "yes"
		}
		if known.OutputLimit > 0 {
			model.MaxTokens = int64(known.OutputLimit)
		}
		if known.Reasoning.Supported && len(known.Reasoning.Levels) > 0 {
			model.ReasoningSupport = "yes"
		}
	}
	var supportsTools *bool
	var contextLength int64
	var reasoningLevels []llm.ThinkingLevel
	var apiType APIType
	switch row.ProviderType {
	case "anthropic":
		model.Endpoint = strings.TrimRight(row.Endpoint, "/") + "/messages"
		apiType = APITypeAnthropicMessages
	case "openai":
		apiType = APITypeOpenAIChat
	case "ollama":
		apiType = APITypeOllama
		// Capabilities come from the snapshot, never from models.dev.
		model.ImageSupport = "no"
		model.ReasoningSupport = "no"
		model.MaxTokens = ollamaOutputCap
		if exact && known.OutputLimit > 0 {
			// Only cloud endpoints resolve against a catalog (ollama-cloud);
			// the catalog's output limit replaces the cap there.
			model.MaxTokens = int64(known.OutputLimit)
		}
		if snapshot != nil {
			if snapshot.Vision {
				model.ImageSupport = "yes"
			}
			if snapshot.Thinking {
				model.ReasoningSupport = "yes"
			}
			if snapshot.ContextLength > 0 && snapshot.ContextLength < model.MaxTokens {
				model.MaxTokens = snapshot.ContextLength
			}
			tools := snapshot.Tools
			supportsTools = &tools
			contextLength = snapshot.ContextLength
		}
	case "llama.cpp":
		// Same local-server handling as ollama, minus the catalog-exact
		// output-limit lift above (llama.cpp never resolves against the
		// catalog), so only the protocol differs.
		apiType = APITypeLlamaCpp
		model.ImageSupport = "no"
		model.ReasoningSupport = "no"
		model.MaxTokens = ollamaOutputCap
		if snapshot != nil {
			if snapshot.Vision {
				model.ImageSupport = "yes"
			}
			if snapshot.Thinking {
				model.ReasoningSupport = "yes"
			}
			if snapshot.ContextLength > 0 && snapshot.ContextLength < model.MaxTokens {
				model.MaxTokens = snapshot.ContextLength
			}
			tools := snapshot.Tools
			supportsTools = &tools
			contextLength = snapshot.ContextLength
			for _, name := range snapshot.ReasoningLevels {
				if level := llm.ParseThinkingLevel(name); level != llm.ThinkingLevelDefault {
					reasoningLevels = append(reasoningLevels, level)
				}
			}
		}
	case "openai-responses":
		apiType = APITypeOpenAIResponses
	case "gemini", "gemini-interactions":
		apiType = APITypeGemini
		if row.ProviderType == "gemini-interactions" {
			apiType = APITypeGeminiInteractions
		}
		if _, known := modelsdev.LookupOutputLimit(row.Endpoint, wire); known {
			model.MaxTokens = 0
		}
		model.ReasoningSupport = "auto"
	default:
		return serviceEntry{}, fmt.Errorf("unsupported provider type: %s", row.ProviderType)
	}
	cfg, _ := customServiceConfig(&model, m.httpc)
	cfg.DisableReasoning = model.ReasoningSupport == "no"
	cfg.ReasoningLevels = reasoningLevels
	if catalog := ByID(wire); exact && catalog != nil && apiType == APITypeOpenAIResponses && catalog.APIType == apiType {
		cfg.OpenAIModel.TextVerbosity, cfg.OpenAIModel.SupportsApplyPatch = catalog.OpenAI.TextVerbosity, catalog.OpenAI.SupportsApplyPatch
	}
	isGemini := apiType == APITypeGemini || apiType == APITypeGeminiInteractions
	service := wrapReasoningService(NewService(cfg), &model).(*reasoningService)
	service.disableWebSearch = !isGemini
	// Advertise levels without imposing a custom-model override map. Local
	// server types advertise the exact level set from their adapter.
	if !isGemini && !reportsOwnMetadata(row.ProviderType) {
		service.levels = known.Reasoning.Levels
	}

	label := row.DisplayName
	if label == "" {
		label = row.Endpoint
	}
	provider := ProviderOpenAI
	switch {
	case row.ProviderType == "anthropic":
		provider = ProviderAnthropic
	case isGemini:
		provider = ProviderGemini
	case row.ProviderType == "ollama":
		provider = ProviderOllama
	case row.ProviderType == "llama.cpp":
		provider = ProviderLlamaCpp
	}
	return serviceEntry{
		service: service, provider: provider, modelID: model.ModelID, sourceID: row.ProviderID,
		serviceRevision: ConnectionRevision(row.ProviderType, row.Endpoint, row.APIKey, wire), source: label, displayName: model.DisplayName,
		baseURL: row.Endpoint, apiType: apiType, apiModelName: wire, releaseDate: known.ReleaseDate,
		supportsTools: supportsTools, contextLength: contextLength,
	}, nil
}
