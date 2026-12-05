package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"shelley.exe.dev/db"
	"shelley.exe.dev/models"
	"shelley.exe.dev/models/modelsdev"
)

func TestModelListReportsOllamaRoutes(t *testing.T) {
	database, cleanup := db.NewTestDB(t)
	defer cleanup()
	row := db.ModelProvider{
		ProviderID: "local", ProviderType: "ollama", Endpoint: "http://localhost:11434/v1",
		DisplayName: "Ollama (localhost:11434)",
		Models: []db.ProviderModel{{
			ID: "gpt-oss:20b", Name: "GPT OSS", Tools: true, Thinking: true, ContextLength: 131072,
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
	id := models.ProviderRouteID("local", "gpt-oss:20b")
	for _, info := range s.getModelList() {
		if info.ID != id {
			continue
		}
		if !info.Ready || info.APIType != "ollama" || info.BaseURL != "http://localhost:11434/v1" ||
			info.DisplayName != "GPT OSS" || info.SourceID != "local" {
			t.Fatalf("route = %+v", info)
		}
		return
	}
	t.Fatalf("model list is missing %s: %+v", id, s.getModelList())
}

func TestModelListOllamaToolsAndContext(t *testing.T) {
	database := testDB(t)
	for _, row := range []db.ModelProvider{
		{
			ProviderID: "local", ProviderType: "ollama", Endpoint: "http://localhost:11434/v1",
			DisplayName: "Ollama (localhost:11434)",
			Models: []db.ProviderModel{
				{ID: "with-tools", Name: "With Tools", Tools: true, ContextLength: 131072},
				{ID: "without-tools", Name: "Without Tools"},
			},
		},
		{
			ProviderID: "cloud", ProviderType: "openai", Endpoint: "https://api.openai.com/v1",
			APIKey: "secret", Models: []db.ProviderModel{{ID: "gpt-6.1-sol"}},
		},
	} {
		if err := database.CreateModelProvider(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}
	manager, err := models.NewManager(&models.Config{DB: database})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.RefreshProviders(); err != nil {
		t.Fatal(err)
	}
	s := &Server{db: database, llmManager: manager, logger: slog.Default()}
	rec := httptest.NewRecorder()
	s.handleModels(rec, httptest.NewRequest(http.MethodGet, "/api/models", nil))

	var got []map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]map[string]any, len(got))
	for _, m := range got {
		byID[m["id"].(string)] = m
	}

	withTools := byID[models.ProviderRouteID("local", "with-tools")]
	if withTools == nil {
		t.Fatalf("model list is missing with-tools: %+v", got)
	}
	if withTools["supports_tools"] != true {
		t.Errorf("with-tools supports_tools = %v, want true", withTools["supports_tools"])
	}
	if withTools["max_context_tokens"] != float64(131072) {
		t.Errorf("with-tools max_context_tokens = %v, want 131072", withTools["max_context_tokens"])
	}

	withoutTools := byID[models.ProviderRouteID("local", "without-tools")]
	if withoutTools == nil {
		t.Fatalf("model list is missing without-tools: %+v", got)
	}
	if supportsTools, ok := withoutTools["supports_tools"]; !ok || supportsTools != false {
		t.Errorf("without-tools supports_tools = %v (present %t), want false", supportsTools, ok)
	}
	if _, ok := withoutTools["max_context_tokens"]; ok {
		t.Errorf("unknown context was reported: max_context_tokens = %v", withoutTools["max_context_tokens"])
	}

	cloud := byID[models.ProviderRouteID("cloud", "gpt-6.1-sol")]
	if cloud == nil {
		t.Fatalf("model list is missing the non-Ollama route: %+v", got)
	}
	if supportsTools, ok := cloud["supports_tools"]; ok {
		t.Errorf("non-Ollama route reported supports_tools = %v", supportsTools)
	}
	wantContext, _ := modelsdev.LookupContextLimit("https://api.openai.com/v1", "gpt-6.1-sol")
	if cloud["max_context_tokens"] != float64(wantContext) {
		t.Errorf("non-Ollama max_context_tokens = %v, want %d", cloud["max_context_tokens"], wantContext)
	}
}

func TestSelectingNoToolsOllamaModelKeepsToolSettings(t *testing.T) {
	database := testDB(t)
	row := db.ModelProvider{
		ProviderID: "local", ProviderType: "ollama", Endpoint: "http://localhost:11434/v1",
		DisplayName: "Ollama (localhost:11434)",
		Models: []db.ProviderModel{
			{ID: "with-tools", Name: "With Tools", Tools: true, ContextLength: 131072},
			{ID: "without-tools", Name: "Without Tools", ContextLength: 131072},
		},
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
	s := &Server{db: database, llmManager: manager, logger: slog.Default()}

	withTools := models.ProviderRouteID("local", "with-tools")
	withoutTools := models.ProviderRouteID("local", "without-tools")
	cur := ConversationSettings{Settings: Settings{
		Model:         withTools,
		ToolOverrides: map[string]string{"bash": "off"},
	}}
	next, err := s.resolveSettings(t.Context(), cur, SettingsChange{Model: &withoutTools}, s.getModelList())
	if err != nil {
		t.Fatal(err)
	}
	if next.Model != withoutTools {
		t.Fatalf("model = %q, want %q", next.Model, withoutTools)
	}
	if next.ToolOverrides["bash"] != "off" {
		t.Errorf("tool overrides = %v, want bash off", next.ToolOverrides)
	}
}
