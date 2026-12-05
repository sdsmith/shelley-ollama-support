package server

import (
	"testing"

	"shelley.exe.dev/db"
	"shelley.exe.dev/models"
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
