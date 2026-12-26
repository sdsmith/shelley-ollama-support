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

func TestSavedLlamaCppProviderRoute(t *testing.T) {
	for _, tc := range []struct {
		name          string
		context       int64
		vision        bool
		thinking      bool
		wantOutputCap int
	}{
		{"context caps output", 4096, false, false, 4096},
		{"large context keeps the ceiling", 1048576, false, false, ollamaOutputCap},
		{"unknown context uses the ceiling", 0, false, false, ollamaOutputCap},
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
				ProviderID: "local", ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1",
				DisplayName: "Local llama.cpp",
				Models: []db.ProviderModel{{
					ID: "qwen2.gguf", Name: "Qwen2", Tools: false, Thinking: tc.thinking,
					Vision: tc.vision, ContextLength: tc.context,
				}},
			}, "qwen2.gguf")
			if err != nil {
				t.Fatal(err)
			}
			if entry.provider != ProviderLlamaCpp || entry.apiType != APITypeLlamaCpp ||
				entry.baseURL != upstream.URL+"/v1" || entry.displayName != "Qwen2" {
				t.Fatalf("entry = %+v", entry)
			}
			if got := entry.service.SupportsImages(); got != tc.vision {
				t.Errorf("images = %t, want %t", got, tc.vision)
			}
			wrapped := entry.service.(*reasoningService)
			if wrapped.SupportsServerSideWebSearch() {
				t.Error("llama.cpp route advertised server-side web search")
			}
			if tc.thinking {
				if !wrapped.SupportsReasoning() {
					t.Error("thinking model does not advertise reasoning")
				}
			} else if wrapped.SupportsReasoning() {
				t.Error("non-thinking model advertises reasoning")
			}
			if _, err := entry.service.Do(t.Context(), &llm.Request{
				Messages: []llm.Message{llm.UserStringMessage("hi")},
			}); err != nil {
				t.Fatal(err)
			}
			if gotPath != "/v1/chat/completions" || gotModel != "qwen2.gguf" {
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

// The snapshot's advertised reasoning levels flow into the adapter, so the
// route offers exactly the server's vocabulary plus off, and an unset
// conversation level sends no reasoning_effort.
func TestSavedLlamaCppProviderRouteReasoningLevels(t *testing.T) {
	var gotBody map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"r","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	defer upstream.Close()
	manager, err := NewManager(&Config{HTTPC: upstream.Client()})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := manager.providerEntry(db.ModelProvider{
		ProviderID: "local", ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1",
		DisplayName: "Local llama.cpp",
		Models: []db.ProviderModel{{
			ID: "qwen2.gguf", Name: "Qwen2", Thinking: true, ContextLength: 4096,
			ReasoningLevels: []string{"low", "high", "xhigh"},
		}},
	}, "qwen2.gguf")
	if err != nil {
		t.Fatal(err)
	}
	want := []llm.ThinkingLevel{llm.ThinkingLevelOff, llm.ThinkingLevelLow, llm.ThinkingLevelHigh, llm.ThinkingLevelXHigh}
	if got := llm.SupportedReasoningLevels(entry.service); !slices.Equal(got, want) {
		t.Fatalf("levels = %v, want %v", got, want)
	}
	if got := llm.ServiceDefaultReasoningLevel(entry.service); got != "" {
		t.Fatalf("default level = %q, want empty (provider default)", got)
	}
	if _, err := entry.service.Do(t.Context(), &llm.Request{
		Messages:      []llm.Message{llm.UserStringMessage("hi")},
		ThinkingLevel: llm.ThinkingLevelHigh,
	}); err != nil {
		t.Fatal(err)
	}
	if got := gotBody["reasoning_effort"]; got != "high" {
		t.Fatalf("reasoning_effort = %#v, want high", got)
	}
	gotBody = nil
	if _, err := entry.service.Do(t.Context(), &llm.Request{
		Messages: []llm.Message{llm.UserStringMessage("hi")},
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := gotBody["reasoning_effort"]; ok {
		t.Fatalf("reasoning_effort = %#v, want absent", gotBody["reasoning_effort"])
	}
}

func TestLlamaCppModelInfoCapabilities(t *testing.T) {
	database, cleanup := db.NewTestDB(t)
	t.Cleanup(cleanup)
	for _, row := range []db.ModelProvider{
		{
			ProviderID: "local", ProviderType: "llama.cpp", Endpoint: "http://localhost:8080/v1",
			DisplayName: "llama.cpp (localhost:8080)",
			Models: []db.ProviderModel{
				{ID: "with-tools", Name: "With Tools", Tools: true, ContextLength: 4096},
				{ID: "without-tools", Name: "Without Tools"},
			},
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
	withTools := manager.GetModelInfo(ProviderRouteID("local", "with-tools"))
	if withTools == nil {
		t.Fatalf("model info is missing with-tools")
	}
	if withTools.Provider != ProviderLlamaCpp || withTools.APIType != string(APITypeLlamaCpp) {
		t.Fatalf("info = %+v", withTools)
	}
	if withTools.SupportsTools == nil || !*withTools.SupportsTools {
		t.Error("with-tools does not report tools")
	}
	if withTools.ContextLength != 4096 {
		t.Errorf("with-tools context length = %d, want 4096", withTools.ContextLength)
	}
	withoutTools := manager.GetModelInfo(ProviderRouteID("local", "without-tools"))
	if withoutTools == nil {
		t.Fatalf("model info is missing without-tools")
	}
	if withoutTools.SupportsTools != nil && *withoutTools.SupportsTools {
		t.Error("without-tools reports tools")
	}
	if withoutTools.ContextLength != 0 {
		t.Errorf("unknown context was reported: %d", withoutTools.ContextLength)
	}
}
