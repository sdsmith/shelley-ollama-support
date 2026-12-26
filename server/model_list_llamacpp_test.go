package server

import (
	"slices"
	"testing"

	"shelley.exe.dev/db"
	"shelley.exe.dev/models"
)

// The llama.cpp route's snapshot metadata surfaces in the model list entry
// (the picker's data), and /model accepts exactly the levels the server
// advertises plus off.
func TestModelListLlamaCppRouteCapabilities(t *testing.T) {
	database := testDB(t)
	row := db.ModelProvider{
		ProviderID: "local", ProviderType: "llama.cpp", Endpoint: "http://localhost:8080/v1",
		DisplayName: "llama.cpp (localhost:8080)",
		Models: []db.ProviderModel{{
			ID: "qwen2.gguf", Name: "Qwen2", Tools: true, Thinking: true, ContextLength: 4096,
			ReasoningLevels: []string{"low", "high", "xhigh"},
		}},
	}
	if err := database.CreateModelProvider(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	manager, err := models.NewManager(&models.Config{DB: database})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.RefreshProviders(); err != nil {
		t.Fatal(err)
	}
	s := &Server{llmManager: manager}
	id := models.ProviderRouteID("local", "qwen2.gguf")
	list := s.getModelList()
	var info *ModelInfo
	for i := range list {
		if list[i].ID == id {
			info = &list[i]
			break
		}
	}
	if info == nil {
		t.Fatalf("model list is missing %s: %+v", id, list)
	}
	if info.SupportsTools == nil || !*info.SupportsTools {
		t.Error("route does not report tools")
	}
	if !info.SupportsReasoning {
		t.Error("route does not report reasoning")
	}
	if !slices.Equal(info.ReasoningLevels, []string{"off", "low", "high", "xhigh"}) {
		t.Errorf("reasoning_levels = %v, want [off low high xhigh]", info.ReasoningLevels)
	}
	if info.DefaultReasoningLevel != "" {
		t.Errorf("default_reasoning_level = %q, want empty (provider default)", info.DefaultReasoningLevel)
	}
	if info.MaxContextTokens != 4096 {
		t.Errorf("max_context_tokens = %d, want 4096", info.MaxContextTokens)
	}
	for _, level := range []string{"off", "low", "high", "xhigh"} {
		if msg := validateModelReasoningLevel(info, level); msg != "" {
			t.Errorf("validateModelReasoningLevel(%q) = %q, want accepted", level, msg)
		}
	}
	for _, level := range []string{"minimal", "medium", "max"} {
		if msg := validateModelReasoningLevel(info, level); msg == "" {
			t.Errorf("validateModelReasoningLevel(%q) accepted, want rejected", level)
		}
	}
}
