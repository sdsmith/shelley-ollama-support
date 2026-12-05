package models

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"shelley.exe.dev/db"
	"shelley.exe.dev/llm"
)

// addOllamaCloudRoute registers provider routes for an Ollama Cloud
// connection (endpoint https://ollama.com/v1) like the other saved-route
// test helpers do.
func addOllamaCloudRoute(t *testing.T, manager *Manager, models ...db.ProviderModel) {
	t.Helper()
	row := db.ModelProvider{
		ProviderID: "cloud", ProviderType: "ollama", Endpoint: "https://ollama.com/v1",
		APIKey: "secret", DisplayName: "Ollama (ollama.com)",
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

// TestOllamaCloudConversationFollowsStandardWorkhorseSelection proves a cloud
// conversation picks its workhorse through the standard selection: the
// same-connection cheap family when the model name classifies, otherwise the
// configured fallback providers.
func TestOllamaCloudConversationFollowsStandardWorkhorseSelection(t *testing.T) {
	manager := newWorkhorseManager(t,
		Built{ID: "claude-haiku-5.5", Provider: ProviderAnthropic, ReleaseDate: "2026-10-07",
			Service: &recordingService{provider: "anthropic"}},
	)
	flash, pro, oss := ProviderRouteID("cloud", "deepseek-v4.1-flash"),
		ProviderRouteID("cloud", "deepseek-v4-pro"), ProviderRouteID("cloud", "gpt-oss:120b")
	addOllamaCloudRoute(t, manager,
		db.ProviderModel{ID: "deepseek-v4.1-flash", Tools: true, Thinking: true},
		db.ProviderModel{ID: "deepseek-v4-pro", Tools: true, Thinking: true},
		db.ProviderModel{ID: "gpt-oss:120b", Tools: true, Thinking: true},
	)

	if got := manager.GetWorkhorseModelID(pro); got != flash {
		t.Errorf("cloud conversation with a cheap same-connection family picked %q, want %q", got, flash)
	}
	if got := manager.GetWorkhorseModelID(oss); got != "claude-haiku-5.5" {
		t.Errorf("cloud conversation without a family picked %q, want %q", got, "claude-haiku-5.5")
	}
}

// TestOllamaCloudNeverFallsBackToSameModel proves the same-model pick is gone
// for cloud conversations: with no other route available, strict selection
// fails instead of returning the conversation model.
func TestOllamaCloudNeverFallsBackToSameModel(t *testing.T) {
	manager := newWorkhorseManager(t)
	addOllamaCloudRoute(t, manager, db.ProviderModel{ID: "gpt-oss:120b", Tools: true})

	if _, err := manager.GetWorkhorseServiceNoFallback(ProviderRouteID("cloud", "gpt-oss:120b")); err == nil {
		t.Error("cloud conversation fell back to its own model through the same-model path")
	}
}

// TestOllamaCloudIsNeverAFallbackWorkhorse proves that cloud Ollama models are
// excluded from fallback selection for conversations on other providers, as
// local Ollama models are.
func TestOllamaCloudIsNeverAFallbackWorkhorse(t *testing.T) {
	manager := newWorkhorseManager(t,
		Built{ID: "grok-4.5", Provider: ProviderXAI, Service: &recordingService{provider: "xai"}},
	)
	addOllamaCloudRoute(t, manager, db.ProviderModel{ID: "deepseek-v4.1-flash", Tools: true})

	if got := manager.GetWorkhorseModelID("grok-4.5"); got != "grok-4.5" {
		t.Errorf("GetWorkhorseModelID(grok-4.5) = %q, want the conversation model", got)
	}
	if _, err := manager.GetWorkhorseServiceNoFallback("grok-4.5"); err == nil {
		t.Error("strict selection routed a non-Ollama conversation to a cloud Ollama model")
	}
}

// TestOllamaCloudWorkhorseSatisfiesReasoningOff proves the reasoning-off
// contract holds for a workhorse selected through the standard cloud path.
func TestOllamaCloudWorkhorseSatisfiesReasoningOff(t *testing.T) {
	var body map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"r","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(&Config{HTTPC: &http.Client{Transport: cloudRoundTripper{target: target}}})
	if err != nil {
		t.Fatal(err)
	}
	addOllamaCloudRoute(t, manager,
		db.ProviderModel{ID: "deepseek-v4.1-flash", Tools: true, Thinking: true},
		db.ProviderModel{ID: "deepseek-v4-pro", Tools: true, Thinking: true},
	)

	service, err := manager.GetWorkhorseServiceWithoutReasoning(ProviderRouteID("cloud", "deepseek-v4-pro"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Do(t.Context(), &llm.Request{
		Messages:      []llm.Message{llm.UserStringMessage("hi")},
		ThinkingLevel: llm.ThinkingLevelOff,
	}); err != nil {
		t.Fatal(err)
	}
	if model, _ := body["model"].(string); model != "deepseek-v4.1-flash" {
		t.Errorf("workhorse request model = %q, want deepseek-v4.1-flash", model)
	}
	if effort, set := body["reasoning_effort"]; !set || effort != "none" {
		t.Errorf("reasoning_effort = (%v, set %t), want (none, true)", effort, set)
	}
}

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
