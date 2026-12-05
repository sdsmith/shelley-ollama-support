package models

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"shelley.exe.dev/db"
	"shelley.exe.dev/llm"
)

func TestSavedOllamaProviderRoute(t *testing.T) {
	for _, tc := range []struct {
		name          string
		context       int64
		vision        bool
		thinking      bool
		wantOutputCap int
	}{
		{"context caps output", 131072, true, true, ollamaOutputCap},
		{"small context caps output", 16000, false, true, 16000},
		{"unknown context uses the ceiling", 0, false, true, ollamaOutputCap},
		{"without thinking disables reasoning", 0, false, false, ollamaOutputCap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath, gotModel string
			var gotBody map[string]any
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
					t.Error(err)
				}
				gotModel, _ = gotBody["model"].(string)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"id":"r","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
			}))
			defer upstream.Close()
			manager, err := NewManager(&Config{HTTPC: upstream.Client()})
			if err != nil {
				t.Fatal(err)
			}
			entry, err := manager.providerEntry(db.ModelProvider{
				ProviderID: "local", ProviderType: "ollama", Endpoint: upstream.URL + "/v1",
				DisplayName: "Local Ollama",
				Models: []db.ProviderModel{{
					ID: "gpt-oss:20b", Name: "GPT OSS", Tools: true, Thinking: tc.thinking,
					Vision: tc.vision, ContextLength: tc.context,
				}},
			}, "gpt-oss:20b")
			if err != nil {
				t.Fatal(err)
			}
			if entry.provider != ProviderOllama || entry.apiType != APITypeOllama ||
				entry.baseURL != upstream.URL+"/v1" || entry.displayName != "GPT OSS" {
				t.Fatalf("entry = %+v", entry)
			}
			if got := entry.service.SupportsImages(); got != tc.vision {
				t.Errorf("images = %t, want %t", got, tc.vision)
			}
			wrapped := entry.service.(*reasoningService)
			if wrapped.SupportsServerSideWebSearch() {
				t.Error("Ollama route advertised server-side web search")
			}
			if tc.thinking {
				if !wrapped.SupportsReasoning() {
					t.Error("thinking model does not advertise reasoning")
				}
				wantLevels := []llm.ThinkingLevel{
					llm.ThinkingLevelOff, llm.ThinkingLevelMinimal, llm.ThinkingLevelLow,
					llm.ThinkingLevelMedium, llm.ThinkingLevelHigh, llm.ThinkingLevelXHigh,
					llm.ThinkingLevelMax,
				}
				if got := wrapped.SupportedReasoningLevels(); !slices.Equal(got, wantLevels) {
					t.Errorf("levels = %v, want %v", got, wantLevels)
				}
				if got := wrapped.DefaultReasoningLevel(); got != "medium" {
					t.Errorf("default level = %q, want medium", got)
				}
			} else {
				if wrapped.SupportsReasoning() {
					t.Error("non-thinking model advertises reasoning")
				}
				if levels := wrapped.SupportedReasoningLevels(); levels != nil {
					t.Errorf("levels = %v, want none", levels)
				}
			}
			if _, err := entry.service.Do(t.Context(), &llm.Request{
				Messages: []llm.Message{llm.UserStringMessage("hi")},
			}); err != nil {
				t.Fatal(err)
			}
			if gotPath != "/v1/chat/completions" || gotModel != "gpt-oss:20b" {
				t.Errorf("request = %s model %q", gotPath, gotModel)
			}
			if gotBody["max_completion_tokens"] != float64(tc.wantOutputCap) {
				t.Errorf("max_completion_tokens = %v, want %d", gotBody["max_completion_tokens"], tc.wantOutputCap)
			}
			if _, ok := gotBody["max_tokens"]; ok {
				t.Error("legacy max_tokens was sent")
			}
		})
	}
}

func TestOllamaModelInfoCapabilities(t *testing.T) {
	database, cleanup := db.NewTestDB(t)
	t.Cleanup(cleanup)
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
	manager, err := NewManager(&Config{DB: database})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.RefreshProviders(); err != nil {
		t.Fatal(err)
	}

	yes, no := true, false
	for _, tc := range []struct {
		name        string
		id          string
		wantTools   *bool
		wantContext int64
	}{
		{"tools supported", ProviderRouteID("local", "with-tools"), &yes, 131072},
		{"tools unsupported", ProviderRouteID("local", "without-tools"), &no, 0},
		{"model outside the snapshot", ProviderRouteID("local", "not-in-snapshot"), nil, 0},
		{"non-ollama route", ProviderRouteID("cloud", "gpt-6.1-sol"), nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := manager.GetModelInfo(tc.id)
			if info == nil {
				t.Fatalf("no info for %s", tc.id)
			}
			switch {
			case tc.wantTools == nil && info.SupportsTools != nil:
				t.Errorf("supports_tools = %v, want unknown", *info.SupportsTools)
			case tc.wantTools != nil && (info.SupportsTools == nil || *info.SupportsTools != *tc.wantTools):
				t.Errorf("supports_tools = %v, want %v", info.SupportsTools, *tc.wantTools)
			}
			if info.ContextLength != tc.wantContext {
				t.Errorf("context length = %d, want %d", info.ContextLength, tc.wantContext)
			}
		})
	}
}

func TestOllamaRoutesSurviveRestartFromSnapshot(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer upstream.Close()
	database, cleanup := db.NewTestDB(t)
	t.Cleanup(cleanup)
	row := db.ModelProvider{
		ProviderID: "local", ProviderType: "ollama", Endpoint: upstream.URL + "/v1",
		DisplayName: "Ollama (local)", Models: []db.ProviderModel{{
			ID: "gpt-oss:20b", Name: "GPT OSS", Tools: true, Thinking: true,
			Vision: true, ContextLength: 131072,
		}},
	}
	if err := database.CreateModelProvider(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(&Config{DB: database, HTTPC: upstream.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.RefreshProviders(); err != nil {
		t.Fatal(err)
	}
	id := ProviderRouteID("local", "gpt-oss:20b")
	info := manager.GetModelInfo(id)
	if info == nil || info.Provider != ProviderOllama || info.APIType != string(APITypeOllama) ||
		info.DisplayName != "GPT OSS" || info.SourceID != "local" || info.Source != "Ollama (local)" {
		t.Fatalf("info = %+v", info)
	}
	service, err := manager.GetService(id)
	if err != nil || !service.SupportsImages() {
		t.Fatalf("service = %v, error = %v", service, err)
	}
	if calls != 0 {
		t.Fatalf("route setup contacted the server %d times", calls)
	}
}
