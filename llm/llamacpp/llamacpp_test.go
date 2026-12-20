package llamacpp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"shelley.exe.dev/llm"
)

// captureRequest records the subscription-shaped request a llama.cpp service
// sends. decode fails the test when the body is not JSON.
type captureRequest struct {
	header http.Header
	body   map[string]any
}

func (c *captureRequest) decode(t *testing.T, r *http.Request) {
	t.Helper()
	c.header = r.Header.Clone()
	if err := json.NewDecoder(r.Body).Decode(&c.body); err != nil {
		t.Fatalf("decode request: %v", err)
	}
}

func chatResponse(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"id":"r","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
}

func TestServiceRequestShape(t *testing.T) {
	for _, tc := range []struct {
		name     string
		apiKey   string
		wantAuth string
	}{
		{name: "empty key sends no authorization header"},
		{name: "configured key sends a bearer header", apiKey: "secret", wantAuth: "Bearer secret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var captured captureRequest
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				captured.decode(t, r)
				chatResponse(w)
			}))
			defer upstream.Close()

			service := New(Config{
				URL: upstream.URL + "/v1", APIKey: tc.apiKey,
				Model: "test-model.gguf", Thinking: true, MaxTokens: 12345,
			})
			if _, err := service.Do(t.Context(), &llm.Request{
				Messages: []llm.Message{llm.UserStringMessage("hi")},
			}); err != nil {
				t.Fatal(err)
			}
			if got := captured.header.Get("Authorization"); got != tc.wantAuth {
				t.Fatalf("Authorization = %q, want %q", got, tc.wantAuth)
			}
			if captured.body["max_completion_tokens"] != float64(12345) {
				t.Fatalf("max_completion_tokens = %#v, want 12345", captured.body["max_completion_tokens"])
			}
			if _, ok := captured.body["max_tokens"]; ok {
				t.Fatalf("legacy max_tokens was sent: %#v", captured.body)
			}
		})
	}
}

func TestServiceReasoningLevels(t *testing.T) {
	var captured captureRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.decode(t, r)
		chatResponse(w)
	}))
	defer upstream.Close()

	service := New(Config{URL: upstream.URL + "/v1", Model: "test-model.gguf", Thinking: true, MaxTokens: 4096})
	wantLevels := []llm.ThinkingLevel{
		llm.ThinkingLevelOff, llm.ThinkingLevelMinimal, llm.ThinkingLevelLow,
		llm.ThinkingLevelMedium, llm.ThinkingLevelHigh, llm.ThinkingLevelXHigh,
		llm.ThinkingLevelMax,
	}
	if got := service.SupportedReasoningLevels(); !slices.Equal(got, wantLevels) {
		t.Fatalf("levels = %v, want %v", got, wantLevels)
	}
	if got := service.DefaultReasoningLevel(); got != "medium" {
		t.Fatalf("default level = %q, want medium", got)
	}
	for _, tc := range []struct {
		level llm.ThinkingLevel
		want  string
	}{
		{level: llm.ThinkingLevelOff, want: "none"},
		{level: llm.ThinkingLevelMinimal, want: "minimal"},
		{level: llm.ThinkingLevelLow, want: "low"},
		{level: llm.ThinkingLevelMedium, want: "medium"},
		{level: llm.ThinkingLevelHigh, want: "high"},
		{level: llm.ThinkingLevelXHigh, want: "xhigh"},
		{level: llm.ThinkingLevelMax, want: "max"},
	} {
		t.Run(tc.level.Name(), func(t *testing.T) {
			if _, err := service.Do(t.Context(), &llm.Request{
				Messages:      []llm.Message{llm.UserStringMessage("hi")},
				ThinkingLevel: tc.level,
			}); err != nil {
				t.Fatal(err)
			}
			if got := captured.body["reasoning_effort"]; got != tc.want {
				t.Fatalf("reasoning_effort = %#v, want %q", got, tc.want)
			}
		})
	}
}

func TestServiceWithoutThinkingSendsNoReasoningControls(t *testing.T) {
	var captured captureRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.decode(t, r)
		chatResponse(w)
	}))
	defer upstream.Close()

	service := New(Config{URL: upstream.URL + "/v1", Model: "test-model.gguf", Thinking: false, MaxTokens: 4096})
	if service.SupportsReasoning() {
		t.Fatal("non-thinking model advertises reasoning")
	}
	if levels := service.SupportedReasoningLevels(); levels != nil {
		t.Fatalf("levels = %v, want none", levels)
	}
	if _, err := service.Do(t.Context(), &llm.Request{
		Messages:      []llm.Message{llm.UserStringMessage("hi")},
		ThinkingLevel: llm.ThinkingLevelHigh,
	}); err != nil {
		t.Fatal(err)
	}
	if effort, ok := captured.body["reasoning_effort"]; ok {
		t.Fatalf("reasoning_effort = %#v, want absent", effort)
	}
}

func TestServiceSendsImageSupportFlag(t *testing.T) {
	var captured captureRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.decode(t, r)
		chatResponse(w)
	}))
	defer upstream.Close()

	service := New(Config{URL: upstream.URL + "/v1", Model: "test-model.gguf", SupportsImages: true, MaxTokens: 4096})
	if !service.SupportsImages() {
		t.Fatal("vision model does not advertise image support")
	}
	if _, err := service.Do(t.Context(), &llm.Request{
		Messages: []llm.Message{llm.UserStringMessage("hi")},
	}); err != nil {
		t.Fatal(err)
	}
	if got := captured.body["model"]; got != "test-model.gguf" {
		t.Fatalf("model = %#v, want test-model.gguf", got)
	}
}
