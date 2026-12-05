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

// TestOllamaConversationKeepsWorkhorseLocal proves that an Ollama conversation
// uses its own model for background work even when cloud workhorses and other
// local models are available.
func TestOllamaConversationKeepsWorkhorseLocal(t *testing.T) {
	local := &recordingService{provider: "ollama"}
	otherLocal := &recordingService{provider: "ollama"}
	cloud := &recordingService{provider: "anthropic"}
	manager := newWorkhorseManager(t,
		Built{ID: "local-oss", Provider: ProviderOllama, Service: local},
		Built{
			ID: "local-luna", Provider: ProviderOllama,
			APIModelName: "gpt-6-luna", ReleaseDate: "2026-10-01", Service: otherLocal,
		},
		Built{ID: "gpt-6-luna", Provider: ProviderOpenAI, ReleaseDate: "2026-10-01", Service: cloud},
		Built{ID: "claude-haiku-5.5", Provider: ProviderAnthropic, ReleaseDate: "2026-10-07", Service: cloud},
	)

	if got := manager.GetWorkhorseModelID("local-oss"); got != "local-oss" {
		t.Fatalf("GetWorkhorseModelID(local-oss) = %q, want local-oss", got)
	}
	service, err := manager.GetWorkhorseService("local-oss")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Do(t.Context(), &llm.Request{Messages: []llm.Message{llm.UserStringMessage("hi")}}); err != nil {
		t.Fatal(err)
	}
	if got := service.Provider(); got != "ollama" {
		t.Errorf("workhorse provider = %q, want ollama", got)
	}
	if local.calls != 1 || otherLocal.calls != 0 || cloud.calls != 0 {
		t.Errorf("calls = (local %d, other local %d, cloud %d), want (1, 0, 0)",
			local.calls, otherLocal.calls, cloud.calls)
	}

	strict, err := manager.GetWorkhorseServiceNoFallback("local-oss")
	if err != nil {
		t.Fatal(err)
	}
	logged, ok := strict.(*loggingService)
	if !ok || logged.modelID != "local-oss" {
		t.Fatalf("strict workhorse = %#v, want route local-oss", strict)
	}
}

// TestOllamaIsNeverAFallbackWorkhorse proves that Ollama is absent from
// fallback selection for conversations on other providers.
func TestOllamaIsNeverAFallbackWorkhorse(t *testing.T) {
	local := &recordingService{provider: "ollama"}
	manager := newWorkhorseManager(t,
		Built{ID: "grok-4.5", Provider: ProviderXAI, Service: &recordingService{provider: "xai"}},
		Built{
			ID: "local-luna", Provider: ProviderOllama,
			APIModelName: "gpt-6-luna", ReleaseDate: "2026-10-01", Service: local,
		},
	)

	if got := manager.GetWorkhorseModelID("grok-4.5"); got != "grok-4.5" {
		t.Errorf("GetWorkhorseModelID(grok-4.5) = %q, want the conversation model", got)
	}
	if _, err := manager.GetWorkhorseServiceNoFallback("grok-4.5"); err == nil {
		t.Error("strict workhorse selection routed a non-Ollama conversation to Ollama")
	}
}

// TestOllamaWorkhorseSatisfiesReasoningOff proves helpers that require
// reasoning off work with both a thinking and a non-thinking Ollama model.
func TestOllamaWorkhorseSatisfiesReasoningOff(t *testing.T) {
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
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			entry, err := manager.providerEntry(db.ModelProvider{
				ProviderID: "local", ProviderType: "ollama", Endpoint: upstream.URL + "/v1",
				Models: []db.ProviderModel{{ID: "gpt-oss:20b", Thinking: tc.thinking}},
			}, "gpt-oss:20b")
			if err != nil {
				t.Fatal(err)
			}
			manager.services[entry.modelID] = entry
			manager.modelOrder = append(manager.modelOrder, entry.modelID)

			service, err := manager.GetWorkhorseServiceWithoutReasoning(entry.modelID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.Do(t.Context(), &llm.Request{
				Messages:      []llm.Message{llm.UserStringMessage("hi")},
				ThinkingLevel: llm.ThinkingLevelOff,
			}); err != nil {
				t.Fatal(err)
			}
			effort, set := body["reasoning_effort"]
			if set != tc.effortIsSet || effort != tc.wantEffort {
				t.Errorf("reasoning_effort = (%v, set %t), want (%v, set %t)",
					effort, set, tc.wantEffort, tc.effortIsSet)
			}
		})
	}
}
