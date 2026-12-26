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

func TestServiceReasoningLevelsComeFromConfig(t *testing.T) {
	var captured captureRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.decode(t, r)
		chatResponse(w)
	}))
	defer upstream.Close()

	// The levels the server advertises flow in from the snapshot; off is
	// always prepended (the server's list never names it).
	service := New(Config{
		URL: upstream.URL + "/v1", Model: "test-model.gguf", Thinking: true, MaxTokens: 4096,
		ReasoningLevels: []llm.ThinkingLevel{llm.ThinkingLevelLow, llm.ThinkingLevelHigh, llm.ThinkingLevelXHigh},
	})
	wantLevels := []llm.ThinkingLevel{
		llm.ThinkingLevelOff, llm.ThinkingLevelLow, llm.ThinkingLevelHigh, llm.ThinkingLevelXHigh,
	}
	if got := service.SupportedReasoningLevels(); !slices.Equal(got, wantLevels) {
		t.Fatalf("levels = %v, want %v", got, wantLevels)
	}
	for _, tc := range []struct {
		level llm.ThinkingLevel
		want  string
	}{
		{level: llm.ThinkingLevelOff, want: "none"},
		{level: llm.ThinkingLevelLow, want: "low"},
		{level: llm.ThinkingLevelHigh, want: "high"},
		{level: llm.ThinkingLevelXHigh, want: "xhigh"},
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

func TestServiceSendsNoReasoningEffortWithoutChosenLevel(t *testing.T) {
	var captured captureRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.decode(t, r)
		chatResponse(w)
	}))
	defer upstream.Close()

	service := New(Config{
		URL: upstream.URL + "/v1", Model: "test-model.gguf", Thinking: true, MaxTokens: 4096,
		ReasoningLevels: []llm.ThinkingLevel{llm.ThinkingLevelLow},
	})
	// No forced wire default: an unset conversation level sends no
	// reasoning_effort at all and the model thinks at its server-side default.
	if got := service.DefaultReasoningLevel(); got != "" {
		t.Fatalf("default level = %q, want empty (provider default)", got)
	}
	if _, err := service.Do(t.Context(), &llm.Request{
		Messages: []llm.Message{llm.UserStringMessage("hi")},
	}); err != nil {
		t.Fatal(err)
	}
	if effort, ok := captured.body["reasoning_effort"]; ok {
		t.Fatalf("reasoning_effort = %#v, want absent", effort)
	}
}

// A server that claims thinking but advertises no effort vocabulary is a
// self-contradictory wire shape; the adapter still offers off (plus the
// unset provider default) rather than inventing levels.
func TestServiceThinkingWithoutAdvertisedLevelsAdvertisesOnlyOff(t *testing.T) {
	var captured captureRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.decode(t, r)
		chatResponse(w)
	}))
	defer upstream.Close()

	service := New(Config{URL: upstream.URL + "/v1", Model: "test-model.gguf", Thinking: true, MaxTokens: 4096})
	if got := service.SupportedReasoningLevels(); !slices.Equal(got, []llm.ThinkingLevel{llm.ThinkingLevelOff}) {
		t.Fatalf("levels = %v, want [off]", got)
	}
	if _, err := service.Do(t.Context(), &llm.Request{
		Messages:      []llm.Message{llm.UserStringMessage("hi")},
		ThinkingLevel: llm.ThinkingLevelOff,
	}); err != nil {
		t.Fatal(err)
	}
	if got := captured.body["reasoning_effort"]; got != "none" {
		t.Fatalf("reasoning_effort = %#v, want none", got)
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
