package models

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"shelley.exe.dev/db"
	"shelley.exe.dev/llm"
)

// addLlamaCppRoute registers provider routes for a saved llama.cpp
// connection like the other saved-route test helpers do.
func addLlamaCppRoute(t *testing.T, manager *Manager, providerID string, endpoint string, models ...db.ProviderModel) {
	t.Helper()
	row := db.ModelProvider{
		ProviderID: providerID, ProviderType: "llama.cpp", Endpoint: endpoint,
		DisplayName: "llama.cpp (local)",
	}
	for i := range models {
		wire := models[i].ID
		row.Models = models[i : i+1]
		entry, err := manager.providerEntry(row, wire)
		if err != nil {
			t.Fatal(err)
		}
		manager.services[entry.modelID] = entry
		manager.modelOrder = append(manager.modelOrder, entry.modelID)
	}
}

// TestLlamaCppConversationKeepsWorkhorsePinned mirrors the local-ollama pin
// test: background work on a llama.cpp conversation uses its own model even
// when cheap workhorse families and other local models are available.
func TestLlamaCppConversationKeepsWorkhorsePinned(t *testing.T) {
	conversation := &recordingService{provider: "llama.cpp"}
	otherLocal := &recordingService{provider: "llama.cpp"}
	cloud := &recordingService{provider: "anthropic"}
	manager := newWorkhorseManager(t,
		Built{ID: "qwen2.gguf", Provider: ProviderLlamaCpp, Service: conversation},
		Built{
			ID: "luna.gguf", Provider: ProviderLlamaCpp,
			APIModelName: "gpt-6-luna", ReleaseDate: "2026-10-01", Service: otherLocal,
		},
		Built{ID: "gpt-6-luna", Provider: ProviderOpenAI, ReleaseDate: "2026-10-01", Service: cloud},
		Built{ID: "claude-haiku-5.5", Provider: ProviderAnthropic, ReleaseDate: "2026-10-07", Service: cloud},
	)

	if got := manager.GetWorkhorseModelID("qwen2.gguf"); got != "qwen2.gguf" {
		t.Fatalf("GetWorkhorseModelID(qwen2.gguf) = %q, want qwen2.gguf", got)
	}
	service, err := manager.GetWorkhorseService("qwen2.gguf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Do(t.Context(), &llm.Request{Messages: []llm.Message{llm.UserStringMessage("hi")}}); err != nil {
		t.Fatal(err)
	}
	if got := service.Provider(); got != "llama.cpp" {
		t.Errorf("workhorse provider = %q, want llama.cpp", got)
	}
	if conversation.calls != 1 || otherLocal.calls != 0 || cloud.calls != 0 {
		t.Errorf("calls = (conversation %d, other local %d, cloud %d), want (1, 0, 0)",
			conversation.calls, otherLocal.calls, cloud.calls)
	}

	strict, err := manager.GetWorkhorseServiceNoFallback("qwen2.gguf")
	if err != nil {
		t.Fatal(err)
	}
	logged, ok := strict.(*loggingService)
	if !ok || logged.modelID != "qwen2.gguf" {
		t.Fatalf("strict workhorse = %#v, want route qwen2.gguf", strict)
	}
}

// TestLlamaCppIsNeverAFallbackWorkhorse proves that llama.cpp models are
// excluded from fallback selection for conversations on other providers, as
// local ollama and Ollama Cloud models are.
func TestLlamaCppIsNeverAFallbackWorkhorse(t *testing.T) {
	manager := newWorkhorseManager(t,
		Built{ID: "grok-4.5", Provider: ProviderXAI, Service: &recordingService{provider: "xai"}},
	)
	addLlamaCppRoute(t, manager, "local", "http://localhost:8080/v1",
		db.ProviderModel{ID: "gpt-oss-20b.gguf", Tools: true})

	if got := manager.GetWorkhorseModelID("grok-4.5"); got != "grok-4.5" {
		t.Errorf("GetWorkhorseModelID(grok-4.5) = %q, want the conversation model", got)
	}
	if _, err := manager.GetWorkhorseServiceNoFallback("grok-4.5"); err == nil {
		t.Error("strict workhorse selection routed a non-llama.cpp conversation to a llama.cpp model")
	}
}

// TestLlamaCppWorkhorseSatisfiesReasoningOff proves the reasoning-off
// contract holds for a llama.cpp conversation: background requests stay on
// the conversation model with reasoning disabled, mirroring the local-ollama
// test.
func TestLlamaCppWorkhorseSatisfiesReasoningOff(t *testing.T) {
	for _, tc := range []struct {
		name        string
		thinking    bool
		wantEffort  any
		effortIsSet bool
	}{
		{
			name: "thinking model turns thinking off", thinking: true,
			wantEffort: "none", effortIsSet: true,
		},
		{name: "non-thinking model", thinking: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body map[string]any
			var gotPath string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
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
			addLlamaCppRoute(t, manager, "local", upstream.URL+"/v1",
				db.ProviderModel{ID: "qwen2.gguf", Thinking: tc.thinking})

			service, err := manager.GetWorkhorseServiceWithoutReasoning(ProviderRouteID("local", "qwen2.gguf"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.Do(t.Context(), &llm.Request{
				Messages:      []llm.Message{llm.UserStringMessage("hi")},
				ThinkingLevel: llm.ThinkingLevelOff,
			}); err != nil {
				t.Fatal(err)
			}
			if gotPath != "/v1/chat/completions" {
				t.Errorf("request path = %s, want /v1/chat/completions", gotPath)
			}
			effort, set := body["reasoning_effort"]
			if set != tc.effortIsSet || effort != tc.wantEffort {
				t.Errorf("reasoning_effort = (%v, set %t), want (%v, set %t)",
					effort, set, tc.wantEffort, tc.effortIsSet)
			}
		})
	}
}
