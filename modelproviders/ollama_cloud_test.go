package modelproviders

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"shelley.exe.dev/models"
)

// cloudRoundTripper sends requests addressed to ollama.com to target, so tests
// of a connection stored under the canonical cloud endpoint
// https://ollama.com/v1 reach a local fake upstream.
type cloudRoundTripper struct {
	target *url.URL
}

func (rt cloudRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme, clone.URL.Host = rt.target.Scheme, rt.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

// ollamaCloudUpstream runs a fake Ollama server serving tagsJSON at the native
// root of the cloud endpoint, showJSON at /api/show when not empty, and a
// minimal chat completion at the connection endpoint's /v1/chat/completions,
// plus the http client that sends ollama.com requests to it. auth reports the
// Authorization header of the last upstream request, chat the body of the last
// chat request, chats how many chat requests arrived.
func ollamaCloudUpstream(t *testing.T, tagsJSON, showJSON string) (*httptest.Server, func() string, func() string, func() int, *http.Client) {
	t.Helper()
	auth, chat, chats := "", "", 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, tagsJSON)
		case "/api/show":
			if showJSON == "" {
				t.Errorf("unexpected /api/show request")
				return
			}
			fmt.Fprint(w, showJSON)
		case "/v1/chat/completions":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			chat = string(body)
			chats++
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, ollamaChatResponse)
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	return upstream, func() string { return auth }, func() string { return chat }, func() int { return chats }, &http.Client{Transport: cloudRoundTripper{target: target}}
}

// ollamaChatResponse is a minimal OpenAI-chat completion for a fake upstream.
const ollamaChatResponse = `{"id":"r","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`

// A fake upstream that rejects the key on chat with an auth status fails the
// Check once, with a discovery error naming ollama.com and no upstream detail.
func TestOllamaCloudCheckRejectsABadKey(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var chats int
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/tags":
					fmt.Fprint(w, `{"models":[{"model":"m","capabilities":["completion"],"details":{"context_length":8192}}]}`)
				case "/v1/chat/completions":
					chats++
					http.Error(w, "private upstream detail", status)
				default:
					t.Errorf("discovery path = %q", r.URL.Path)
				}
			}))
			defer upstream.Close()
			target, err := url.Parse(upstream.URL)
			if err != nil {
				t.Fatal(err)
			}
			manager, database := testManager(t, &http.Client{Transport: cloudRoundTripper{target: target}})
			_, err = manager.Check(t.Context(), "", Input{ProviderType: "ollama", Endpoint: "https://ollama.com/v1", APIKey: "secret"})
			if !errors.Is(err, ErrDiscovery) || !strings.Contains(err.Error(), "ollama.com") ||
				strings.Contains(err.Error(), "private upstream detail") {
				t.Fatalf("check with a rejected key: %v", err)
			}
			if chats != 1 {
				t.Fatalf("a rejected key caused %d chat requests, want one", chats)
			}
			if rows, _ := database.GetModelProviders(t.Context()); len(rows) != 0 {
				t.Fatalf("check persisted: %+v", rows)
			}
		})
	}
}

func TestOllamaCloudCheckProbesTheFirstAdmittedModel(t *testing.T) {
	var chats int
	var probed map[string]any
	var auth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, `{"models":[
				{"model":"embed","capabilities":["embedding"],"details":{"context_length":4096}},
				{"model":"first:1b","name":"First","capabilities":["completion","thinking"],"details":{"context_length":8192}},
				{"model":"second:1b","name":"Second","capabilities":["completion"],"details":{"context_length":8192}}
			]}`)
		case "/v1/chat/completions":
			chats++
			auth = r.Header.Get("Authorization")
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(body, &probed); err != nil {
				t.Fatalf("chat body: %s", body)
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, ollamaChatResponse)
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	manager, _ := testManager(t, &http.Client{Transport: cloudRoundTripper{target: target}})
	found, err := manager.Check(t.Context(), "", Input{ProviderType: "ollama", Endpoint: "https://ollama.com/v1", APIKey: "secret"})
	if err != nil || len(found) != 2 || found[0].ID != "first:1b" {
		t.Fatalf("check: %+v, %v", found, err)
	}
	if chats != 1 || auth != "Bearer secret" {
		t.Fatalf("chat requests = %d, authorization = %q", chats, auth)
	}
	if probed["model"] != "first:1b" {
		t.Fatalf("probe model = %#v, want the first admitted model", probed["model"])
	}
	messages, _ := probed["messages"].([]any)
	firstMessage, _ := messages[0].(map[string]any)
	if firstMessage["role"] != "user" || firstMessage["content"] != "hi" {
		t.Fatalf("probe message = %#v, want one user word", firstMessage)
	}
	if probed["max_completion_tokens"] != float64(1) {
		t.Fatalf("probe output cap = %#v, want 1", probed["max_completion_tokens"])
	}
}

func TestOllamaCloudCheckSkipsTheProbeWithoutAdmittedModels(t *testing.T) {
	var chats int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, `{"models":[{"model":"embed","capabilities":["embedding"],"details":{"context_length":4096}}]}`)
		case "/v1/chat/completions":
			chats++
			fmt.Fprint(w, ollamaChatResponse)
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	manager, _ := testManager(t, &http.Client{Transport: cloudRoundTripper{target: target}})
	found, err := manager.Check(t.Context(), "", Input{ProviderType: "ollama", Endpoint: "https://ollama.com/v1", APIKey: "secret"})
	if err != nil || len(found) != 0 {
		t.Fatalf("check: %+v, %v", found, err)
	}
	if chats != 0 {
		t.Fatalf("probe ran for zero admitted models (%d chats)", chats)
	}
}

// An ollama.com-hosted connection of another provider type is admitted by
// Check on discovery alone: the cloud endpoint alone must not probe the key.
func TestOllamaCloudCheckSkipsTheProbeForOtherProviderTypes(t *testing.T) {
	var chats int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"gpt-oss:20b"}]}`)
		case "/v1/chat/completions":
			chats++
			fmt.Fprint(w, ollamaChatResponse)
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	manager, _ := testManager(t, &http.Client{Transport: cloudRoundTripper{target: target}})
	found, err := manager.Check(t.Context(), "", Input{ProviderType: "openai", Endpoint: "https://ollama.com/v1", APIKey: "secret"})
	if err != nil || len(found) != 1 || found[0].ID != "gpt-oss:20b" {
		t.Fatalf("check: %+v, %v", found, err)
	}
	if chats != 0 {
		t.Fatalf("probe ran for a non-ollama connection (%d chats)", chats)
	}
}

// A chat response over discoveryBodyLimit truncates; the probe fails Check
// with the generic verdict instead of reading the rest of the body.
func TestOllamaCloudCheckFailsOnAnOversizedChatResponse(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, `{"models":[{"model":"m","capabilities":["completion"],"details":{"context_length":8192}}]}`)
		case "/v1/chat/completions":
			// A padded id keeps the truncated read from parsing: with the cap
			// the body ends inside the id string, without it the body is a
			// valid completion like ollamaChatResponse.
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"id":"%s","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`, strings.Repeat("x", discoveryBodyLimit))
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	manager, _ := testManager(t, &http.Client{Transport: cloudRoundTripper{target: target}})
	_, err = manager.Check(t.Context(), "", Input{ProviderType: "ollama", Endpoint: "https://ollama.com/v1", APIKey: "secret"})
	if !errors.Is(err, ErrDiscovery) || !strings.Contains(err.Error(), "failed the API key probe") {
		t.Fatalf("check with an oversized chat response: %v", err)
	}
}

func TestOllamaCloudRequiresAPIKey(t *testing.T) {
	manager, _ := testManager(t, nil)
	cloud := Input{ProviderType: "ollama", Endpoint: "https://ollama.com/v1"}
	if _, err := manager.Check(t.Context(), "", cloud); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "api_key is required for Ollama Cloud") {
		t.Fatalf("check a cloud connection with a blank key: %v", err)
	}
	if _, err := manager.Create(t.Context(), cloud); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "api_key is required for Ollama Cloud") {
		t.Fatalf("create a cloud connection with a blank key: %v", err)
	}
}

func TestOllamaCloudUpdateKeepsTheOnlyPossibleKeyRule(t *testing.T) {
	upstream, _, _, _, client := ollamaCloudUpstream(t, `{"models":[{"model":"m","capabilities":["completion"]}]}`, ollamaShowNoContext)
	defer upstream.Close()
	manager, _ := testManager(t, client)
	blank, err := manager.Create(t.Context(), Input{ProviderType: "ollama", Endpoint: "http://localhost:11434/v1"})
	if err != nil {
		t.Fatal(err)
	}
	// A local connection without a key cannot turn into cloud: no key would result.
	empty := Input{ProviderType: "ollama", Endpoint: "https://ollama.com/v1"}
	if _, err := manager.Update(t.Context(), blank.ProviderID, empty); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "api_key is required for Ollama Cloud") {
		t.Fatalf("blank local connection to cloud: %v", err)
	}
	keyed, err := manager.Create(t.Context(), Input{ProviderType: "ollama", Endpoint: "http://localhost:11434/v1", APIKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	// A keyed connection turns into cloud with a blank key: the saved key stays.
	if _, err := manager.Update(t.Context(), keyed.ProviderID, empty); err != nil {
		t.Fatalf("keyed local connection to cloud: %v", err)
	}
}

func TestOllamaCloudLifecycle(t *testing.T) {
	upstream, auth, chat, chats, client := ollamaCloudUpstream(t, `{"models":[{"model":"gpt-oss:20b","name":"GPT OSS","capabilities":["completion","tools","thinking","vision"],"details":{"context_length":131072}}]}`, "")
	defer upstream.Close()
	manager, database := testManager(t, client)
	input := Input{ProviderType: "ollama", Endpoint: "https://ollama.com/v1", APIKey: "secret"}

	// Check sends the key as a bearer token, then probes it with one chat
	// request, and persists nothing.
	found, err := manager.Check(t.Context(), "", input)
	if err != nil || len(found) != 1 || !found[0].Tools || !found[0].Thinking || !found[0].Vision || found[0].ContextLength != 131072 {
		t.Fatalf("check: %+v, %v", found, err)
	}
	if got := auth(); got != "Bearer secret" {
		t.Fatalf("check sent Authorization %q", got)
	}
	if chat() == "" {
		t.Fatalf("check did not probe the key")
	}
	if got := chats(); got != 1 {
		t.Fatalf("check sent %d chat requests, want the one key probe", got)
	}
	rows, _ := database.GetModelProviders(t.Context())
	if len(rows) != 0 {
		t.Fatalf("check persisted: %+v", rows)
	}

	created, err := manager.Create(t.Context(), input)
	if err != nil || created.Endpoint != "https://ollama.com/v1" || created.ProviderType != "ollama" ||
		!created.HasAPIKey || created.ModelCount != 1 {
		t.Fatalf("create: %+v, %v", created, err)
	}
	if want := "Ollama (ollama.com)"; created.DisplayName != want {
		t.Fatalf("display name = %q, want %q", created.DisplayName, want)
	}
	saved, err := database.GetModelProvider(t.Context(), created.ProviderID)
	if err != nil || len(saved.Models) != 1 || saved.Models[0].ID != "gpt-oss:20b" ||
		saved.Models[0].Name != "GPT OSS" || !saved.Models[0].Tools || !saved.Models[0].Thinking ||
		!saved.Models[0].Vision || saved.Models[0].ContextLength != 131072 {
		t.Fatalf("snapshot: %+v, %v", saved, err)
	}
	routeID := models.ProviderRouteID(created.ProviderID, "gpt-oss:20b")
	info := manager.registry.GetModelInfo(routeID)
	if info == nil || info.Provider != models.ProviderOllama || info.APIType != string(models.APITypeOllama) ||
		info.BaseURL != "https://ollama.com/v1" || info.Source != "Ollama (ollama.com)" {
		t.Fatalf("route: %+v", info)
	}
	if _, err := manager.registry.GetService(routeID); err != nil {
		t.Fatalf("route service: %v", err)
	}
	if _, err := manager.Create(t.Context(), input); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate: %v", err)
	}

	// Create rediscovers without probing; the probe was Check's only chat.
	if got := chats(); got != 1 {
		t.Fatalf("create probed the key (%d chat requests)", got)
	}

	// Refresh rediscovers, an edit with a blank key keeps the saved key, and
	// Delete removes the connection and its routes.
	if _, err := manager.Refresh(t.Context(), created.ProviderID); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if got := chats(); got != 1 {
		t.Fatalf("refresh probed the key (%d chat requests)", got)
	}
	renamed := Input{ProviderType: "ollama", Endpoint: "https://ollama.com/v1", DisplayName: "Cloud"}
	if _, err := manager.Update(t.Context(), created.ProviderID, renamed); err != nil {
		t.Fatalf("edit with a blank key: %v", err)
	}
	if got := chats(); got != 1 {
		t.Fatalf("edit probed the key (%d chat requests)", got)
	}
	saved, err = database.GetModelProvider(t.Context(), created.ProviderID)
	if err != nil || saved.APIKey != "secret" || saved.DisplayName != "Cloud" {
		t.Fatalf("edit: %+v, %v", saved, err)
	}
	if err := manager.Delete(t.Context(), created.ProviderID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if manager.registry.HasModel(routeID) {
		t.Fatal("deleted cloud connection kept its routes")
	}
}
