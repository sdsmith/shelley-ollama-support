package modelproviders

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"shelley.exe.dev/db"
	"shelley.exe.dev/models"
)

// ollamaUpstream serves tagsJSON at /api/tags and showJSON at /api/show; an
// empty showJSON means discovery must not ask for a context length.
func ollamaUpstream(t *testing.T, tagsJSON, showJSON string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
}

const ollamaShowNoContext = `{"model_info":{}}`

func TestOllamaProviderLifecycle(t *testing.T) {
	upstream := ollamaUpstream(t, `{"models":[{"model":"gpt-oss:20b","name":"GPT OSS","capabilities":["completion","tools","thinking","vision"],"details":{"context_length":131072}}]}`, "")
	defer upstream.Close()
	manager, database := testManager(t, upstream.Client())

	native := Input{ProviderType: "ollama", Endpoint: upstream.URL}
	if _, err := manager.Check(t.Context(), "", native); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "/v1") {
		t.Fatalf("native base: %v", err)
	}

	input := Input{ProviderType: "ollama", Endpoint: upstream.URL + "/v1/"}
	found, err := manager.Check(t.Context(), "", input)
	if err != nil || len(found) != 1 || !found[0].Tools || !found[0].Thinking || !found[0].Vision || found[0].ContextLength != 131072 {
		t.Fatalf("check: %+v, %v", found, err)
	}
	rows, _ := database.GetModelProviders(t.Context())
	if len(rows) != 0 {
		t.Fatalf("check persisted: %+v", rows)
	}

	created, err := manager.Create(t.Context(), input)
	if err != nil || created.Endpoint != upstream.URL+"/v1" || created.HasAPIKey || created.ModelCount != 1 {
		t.Fatalf("create: %+v, %v", created, err)
	}
	if want := "Ollama (" + strings.TrimPrefix(upstream.URL, "http://") + ")"; created.DisplayName != want {
		t.Fatalf("display name = %q, want %q", created.DisplayName, want)
	}
	saved, err := database.GetModelProvider(t.Context(), created.ProviderID)
	if err != nil || len(saved.Models) != 1 || saved.Models[0].ID != "gpt-oss:20b" ||
		saved.Models[0].Name != "GPT OSS" || !saved.Models[0].Tools || !saved.Models[0].Thinking ||
		!saved.Models[0].Vision || saved.Models[0].ContextLength != 131072 {
		t.Fatalf("snapshot: %+v, %v", saved, err)
	}
	routeID := models.ProviderRouteID(created.ProviderID, "gpt-oss:20b")
	if info := manager.registry.GetModelInfo(routeID); info == nil {
		t.Fatalf("catalog is missing %s", routeID)
	}
	if _, err := manager.registry.GetService(routeID); err != nil {
		t.Fatalf("route service: %v", err)
	}

	// A blank key keeps the saved one, and an origin change is allowed.
	input.Endpoint = upstream.URL + "/v1"
	input.DisplayName = "Local"
	updated, err := manager.Update(t.Context(), created.ProviderID, input)
	if err != nil || updated.DisplayName != "Local" || updated.HasAPIKey {
		t.Fatalf("label update: %+v, %v", updated, err)
	}
	if _, err := manager.Refresh(t.Context(), created.ProviderID); err != nil {
		t.Fatalf("refresh: %v", err)
	}
}

func TestOllamaProviderBlankKeyKeepsExistingKey(t *testing.T) {
	seen := ""
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, `{"models":[{"model":"m","capabilities":["completion"]}]}`)
		case "/api/show":
			fmt.Fprint(w, ollamaShowNoContext)
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
	defer upstream.Close()
	manager, database := testManager(t, upstream.Client())
	created, err := manager.Create(t.Context(), Input{
		ProviderType: "ollama", Endpoint: upstream.URL + "/v1", APIKey: "secret", DisplayName: "Keyed",
	})
	if err != nil || !created.HasAPIKey || seen != "Bearer secret" {
		t.Fatalf("create: %+v, auth %q, %v", created, seen, err)
	}
	if _, err := manager.Update(t.Context(), created.ProviderID, Input{
		ProviderType: "ollama", Endpoint: upstream.URL + "/v1", DisplayName: "Keyed",
	}); err != nil {
		t.Fatal(err)
	}
	saved, err := database.GetModelProvider(t.Context(), created.ProviderID)
	if err != nil || saved.APIKey != "secret" {
		t.Fatalf("blank key dropped the saved key: %+v, %v", saved, err)
	}
}

func TestOllamaProviderOriginChangeAllowedWithBlankKey(t *testing.T) {
	first := ollamaUpstream(t, `{"models":[{"model":"m","capabilities":["completion"]}]}`, ollamaShowNoContext)
	defer first.Close()
	second := ollamaUpstream(t, `{"models":[{"model":"m","capabilities":["completion"]}]}`, ollamaShowNoContext)
	defer second.Close()
	manager, database := testManager(t, first.Client())
	created, err := manager.Create(t.Context(), Input{
		ProviderType: "ollama", Endpoint: first.URL + "/v1", APIKey: "secret", DisplayName: "Moved",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Update(t.Context(), created.ProviderID, Input{
		ProviderType: "ollama", Endpoint: second.URL + "/v1", DisplayName: "Moved",
	}); err != nil {
		t.Fatalf("Ollama origin change with a blank key: %v", err)
	}
	saved, err := database.GetModelProvider(t.Context(), created.ProviderID)
	if err != nil || saved.Endpoint != second.URL+"/v1" || saved.APIKey != "secret" {
		t.Fatalf("updated connection: %+v, %v", saved, err)
	}
}

func TestOllamaProviderDuplicateNamesAndConnections(t *testing.T) {
	upstream := ollamaUpstream(t, `{"models":[{"model":"m","capabilities":["completion"]}]}`, ollamaShowNoContext)
	defer upstream.Close()
	manager, _ := testManager(t, upstream.Client())
	first, err := manager.Create(t.Context(), Input{ProviderType: "ollama", Endpoint: upstream.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.Create(t.Context(), Input{ProviderType: "ollama", Endpoint: upstream.URL + "/v1", APIKey: "other"})
	if err != nil || second.DisplayName != first.DisplayName+" (2)" {
		t.Fatalf("second: %+v, %v", second, err)
	}
	if _, err := manager.Create(t.Context(), Input{ProviderType: "ollama", Endpoint: upstream.URL + "/v1"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate: %v", err)
	}
}

func TestUnsupportedProviderTypeRejected(t *testing.T) {
	manager, _ := testManager(t, nil)
	if _, err := manager.Check(t.Context(), "", Input{ProviderType: "other", Endpoint: "https://example.test/v1"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("error = %v", err)
	}
}

func TestOllamaSnapshotDecodesExistingRows(t *testing.T) {
	database, cleanup := db.NewTestDB(t)
	defer cleanup()
	ctx := t.Context()
	if err := database.CreateModelProvider(ctx, db.ModelProvider{
		ProviderID: "old", ProviderType: "openai", Endpoint: "https://example.test/v1",
		DisplayName: "Old", Models: []db.ProviderModel{{ID: "gpt-5.6-sol", Name: "Sol"}},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := database.GetModelProvider(ctx, "old")
	if err != nil || len(got.Models) != 1 || got.Models[0].Tools || got.Models[0].ContextLength != 0 {
		t.Fatalf("old snapshot: %+v, %v", got, err)
	}
}
