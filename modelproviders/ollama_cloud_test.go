package modelproviders

import (
	"errors"
	"fmt"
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
// root of the cloud endpoint and, when showJSON is not empty, showJSON at
// /api/show, plus the http client that sends ollama.com requests to it. auth
// reports the Authorization header of the last discovery request.
func ollamaCloudUpstream(t *testing.T, tagsJSON, showJSON string) (*httptest.Server, func() string, *http.Client) {
	t.Helper()
	auth := ""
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
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	return upstream, func() string { return auth }, &http.Client{Transport: cloudRoundTripper{target: target}}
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
	upstream, _, client := ollamaCloudUpstream(t, `{"models":[{"model":"m","capabilities":["completion"]}]}`, ollamaShowNoContext)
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
	upstream, auth, client := ollamaCloudUpstream(t, `{"models":[{"model":"gpt-oss:20b","name":"GPT OSS","capabilities":["completion","tools","thinking","vision"],"details":{"context_length":131072}}]}`, "")
	defer upstream.Close()
	manager, database := testManager(t, client)
	input := Input{ProviderType: "ollama", Endpoint: "https://ollama.com/v1", APIKey: "secret"}

	// Check sends the key as a bearer token and persists nothing.
	found, err := manager.Check(t.Context(), "", input)
	if err != nil || len(found) != 1 || !found[0].Tools || !found[0].Thinking || !found[0].Vision || found[0].ContextLength != 131072 {
		t.Fatalf("check: %+v, %v", found, err)
	}
	if got := auth(); got != "Bearer secret" {
		t.Fatalf("check sent Authorization %q", got)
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

	// Refresh rediscovers, an edit with a blank key keeps the saved key, and
	// Delete removes the connection and its routes.
	if _, err := manager.Refresh(t.Context(), created.ProviderID); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	renamed := Input{ProviderType: "ollama", Endpoint: "https://ollama.com/v1", DisplayName: "Cloud"}
	if _, err := manager.Update(t.Context(), created.ProviderID, renamed); err != nil {
		t.Fatalf("edit with a blank key: %v", err)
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
