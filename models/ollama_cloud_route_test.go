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
	"shelley.exe.dev/models/modelsdev"
)

// cloudRoundTripper sends requests addressed to ollama.com to target, so a
// route stored under the canonical cloud endpoint https://ollama.com/v1
// reaches a local fake upstream.
type cloudRoundTripper struct{ target *url.URL }

func (rt cloudRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme, clone.URL.Host = rt.target.Scheme, rt.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

func TestSavedOllamaCloudProviderRoute(t *testing.T) {
	for _, tc := range []struct {
		name        string
		model       string
		context     int64
		wantOutput  int64
		wantRelease string
	}{
		// kimi-k3: the ollama-cloud catalog records output 1048576.
		{"catalog output replaces the cap", "kimi-k3", 0, 1048576, "2026-07-16"},
		{"snapshot context lowers the catalog output", "kimi-k3", 16000, 16000, "2026-07-16"},
		{"unknown model keeps the cap", "future-cloud-model", 0, ollamaOutputCap, ""},
		{"snapshot context lowers the cap", "future-cloud-model", 16000, 16000, ""},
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
			target, err := url.Parse(upstream.URL)
			if err != nil {
				t.Fatal(err)
			}
			manager, err := NewManager(&Config{HTTPC: &http.Client{Transport: cloudRoundTripper{target: target}}})
			if err != nil {
				t.Fatal(err)
			}
			entry, err := manager.providerEntry(db.ModelProvider{
				ProviderID: "cloud", ProviderType: "ollama", Endpoint: "https://ollama.com/v1",
				APIKey: "secret", DisplayName: "Ollama (ollama.com)",
				Models: []db.ProviderModel{{
					ID: tc.model, Name: "Cloud Model", Tools: true, Thinking: true,
					Vision: true, ContextLength: tc.context,
				}},
			}, tc.model)
			if err != nil {
				t.Fatal(err)
			}
			if entry.provider != ProviderOllama || entry.apiType != APITypeOllama ||
				entry.baseURL != "https://ollama.com/v1" || entry.displayName != "Cloud Model" {
				t.Fatalf("entry = %+v", entry)
			}
			if entry.releaseDate != tc.wantRelease {
				t.Errorf("releaseDate = %q, want %q", entry.releaseDate, tc.wantRelease)
			}
			if entry.contextLength != tc.context {
				t.Errorf("contextLength = %d, want %d", entry.contextLength, tc.context)
			}
			if _, err := entry.service.Do(t.Context(), &llm.Request{
				Messages: []llm.Message{llm.UserStringMessage("hi")},
			}); err != nil {
				t.Fatal(err)
			}
			if gotPath != "/v1/chat/completions" || gotModel != tc.model {
				t.Errorf("request = %s model %q", gotPath, gotModel)
			}
			if gotBody["max_completion_tokens"] != float64(tc.wantOutput) {
				t.Errorf("max_completion_tokens = %v, want %d", gotBody["max_completion_tokens"], tc.wantOutput)
			}
			if _, ok := gotBody["max_tokens"]; ok {
				t.Error("legacy max_tokens was sent")
			}
		})
	}
}

func TestSavedOllamaCloudRouteSnapshotCapabilities(t *testing.T) {
	if _, ok := modelsdev.LookupProviderModel("https://ollama.com/v1", "kimi-k3"); !ok {
		t.Fatal("the catalog no longer lists kimi-k3 in ollama-cloud; the fixture must find a replacement")
	}
	manager, err := NewManager(&Config{})
	if err != nil {
		t.Fatal(err)
	}
	// The ollama-cloud catalog records image input and effort reasoning for
	// kimi-k3, a 1048576 context, and a 2026-07-16 release date; the snapshot
	// alone decides what the route advertises.
	entry, err := manager.providerEntry(db.ModelProvider{
		ProviderID: "cloud", ProviderType: "ollama", Endpoint: "https://ollama.com/v1",
		APIKey: "secret", DisplayName: "Ollama (ollama.com)",
		Models: []db.ProviderModel{{ID: "kimi-k3", Name: "Kimi K3", Tools: false, ContextLength: 900000}},
	}, "kimi-k3")
	if err != nil {
		t.Fatal(err)
	}
	if entry.provider != ProviderOllama || entry.apiType != APITypeOllama {
		t.Fatalf("entry = %+v", entry)
	}
	if entry.service.SupportsImages() {
		t.Error("catalog images leaked past the snapshot")
	}
	wrapped := entry.service.(*reasoningService)
	if wrapped.SupportsReasoning() {
		t.Error("catalog reasoning leaked past the snapshot")
	}
	if levels := wrapped.SupportedReasoningLevels(); levels != nil {
		t.Errorf("levels = %v, want none", levels)
	}
	if entry.supportsTools == nil || *entry.supportsTools {
		t.Errorf("supports_tools = %v, want false", entry.supportsTools)
	}
	if entry.contextLength != 900000 {
		t.Errorf("contextLength = %d, want the snapshot's 900000, not the catalog's 1048576", entry.contextLength)
	}
	if entry.releaseDate == "" {
		t.Error("release date missing for an exact catalog match")
	}
}
