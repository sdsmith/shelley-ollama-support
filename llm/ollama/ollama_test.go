package ollama

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"shelley.exe.dev/llm"
)

// captureRequest records the subscription-shaped request an Ollama service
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
				Model: "test-model:latest", Thinking: true, MaxTokens: 12345,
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

func TestServiceStreamsReasoningAndUsage(t *testing.T) {
	var captured captureRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.decode(t, r)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"r","choices":[{"index":0,"delta":{"reasoning":"pondering ","content":"hi"},"finish_reason":""}]}`+"\n\n")
		fmt.Fprint(w, `data: {"id":"r","choices":[{"index":0,"delta":{"reasoning":"more","content":" there"},"finish_reason":"stop"}]}`+"\n\n")
		fmt.Fprint(w, `data: {"id":"r","choices":[],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	var deltas []llm.StreamDelta
	service := New(Config{URL: upstream.URL + "/v1", Model: "test-model:latest", Thinking: true, MaxTokens: 4096})
	response, err := service.Do(t.Context(), &llm.Request{
		Messages: []llm.Message{llm.UserStringMessage("hi")},
		OnStream: func(delta llm.StreamDelta) { deltas = append(deltas, delta) },
	})
	if err != nil {
		t.Fatal(err)
	}
	options, ok := captured.body["stream_options"].(map[string]any)
	if !ok || options["include_usage"] != true {
		t.Fatalf("stream_options = %#v, want include_usage=true", captured.body["stream_options"])
	}
	wantDeltas := []llm.StreamDelta{
		{Type: "thinking", Text: "pondering ", Index: 0},
		{Type: "text", Text: "hi", Index: 1},
		{Type: "thinking", Text: "more", Index: 0},
		{Type: "text", Text: " there", Index: 1},
	}
	if !slices.Equal(deltas, wantDeltas) {
		t.Fatalf("deltas = %#v, want %#v", deltas, wantDeltas)
	}
	if response.Usage.InputTokens != 7 || response.Usage.OutputTokens != 3 {
		t.Fatalf("usage = %+v, want input 7 output 3", response.Usage)
	}
}

func TestServiceReasoningLevels(t *testing.T) {
	var captured captureRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.decode(t, r)
		chatResponse(w)
	}))
	defer upstream.Close()

	service := New(Config{URL: upstream.URL + "/v1", Model: "test-model:latest", Thinking: true, MaxTokens: 4096})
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

	service := New(Config{URL: upstream.URL + "/v1", Model: "test-model:latest", Thinking: false, MaxTokens: 4096})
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

func TestServiceReplaysReasoningContentAcrossToolCalls(t *testing.T) {
	var captured captureRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.decode(t, r)
		chatResponse(w)
	}))
	defer upstream.Close()

	service := New(Config{URL: upstream.URL + "/v1", Model: "test-model:latest", Thinking: true, MaxTokens: 4096})
	if _, err := service.Do(t.Context(), &llm.Request{Messages: []llm.Message{
		{
			Role: llm.MessageRoleAssistant,
			Content: []llm.Content{
				{Type: llm.ContentTypeThinking, Thinking: "I should look"},
				{Type: llm.ContentTypeToolUse, ID: "call_1", ToolName: "bash", ToolInput: json.RawMessage(`{"command":"ls"}`)},
			},
		},
		{
			Role:    llm.MessageRoleUser,
			Content: []llm.Content{{Type: llm.ContentTypeToolResult, ToolUseID: "call_1", ToolResult: []llm.Content{{Type: llm.ContentTypeText, Text: "file"}}}},
		},
		llm.UserStringMessage("continue"),
	}}); err != nil {
		t.Fatal(err)
	}
	messages, _ := captured.body["messages"].([]any)
	if len(messages) < 2 {
		t.Fatalf("messages = %#v", captured.body["messages"])
	}
	assistant, _ := messages[0].(map[string]any)
	if assistant["reasoning_content"] != "I should look" {
		t.Fatalf("assistant reasoning_content = %#v, want replayed thinking", assistant["reasoning_content"])
	}
	if calls, _ := assistant["tool_calls"].([]any); len(calls) != 1 {
		t.Fatalf("assistant tool_calls = %#v", assistant["tool_calls"])
	}
}

func TestOAIPackageHasNoOllamaIdentifiers(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "oai", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToLower(string(content)), "ollama") {
			t.Errorf("%s mentions Ollama", path)
		}
	}
}
