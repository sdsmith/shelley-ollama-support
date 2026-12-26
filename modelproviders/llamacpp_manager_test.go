package modelproviders

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"shelley.exe.dev/models"
)

// llamaCppUpstream serves modelsJSON at /v1/models and propsJSON at /props;
// an empty propsJSON means discovery must not ask for it.
func llamaCppUpstream(t *testing.T, modelsJSON, propsJSON string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, modelsJSON)
		case "/props":
			if propsJSON == "" {
				t.Errorf("unexpected /props request")
				return
			}
			fmt.Fprint(w, propsJSON)
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
}

func TestLlamaCppProviderLifecycle(t *testing.T) {
	upstream := llamaCppUpstream(t, llamaCppModelsJSON, llamaCppPropsJSON)
	defer upstream.Close()
	manager, database := testManager(t, upstream.Client())

	native := Input{ProviderType: "llama.cpp", Endpoint: upstream.URL}
	if _, err := manager.Check(t.Context(), "", native); !errors.Is(err, ErrInvalid) ||
		!strings.Contains(err.Error(), "llama.cpp") || !strings.Contains(err.Error(), "/v1") {
		t.Fatalf("native base: %v", err)
	}

	input := Input{ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1/"}
	found, err := manager.Check(t.Context(), "", input)
	if err != nil || len(found) != 1 || found[0].ID != llamaCppModelID {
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
	if want := "llama.cpp (" + strings.TrimPrefix(upstream.URL, "http://") + ")"; created.DisplayName != want {
		t.Fatalf("display name = %q, want %q", created.DisplayName, want)
	}
	saved, err := database.GetModelProvider(t.Context(), created.ProviderID)
	if err != nil || len(saved.Models) != 1 || saved.Models[0].ID != llamaCppModelID {
		t.Fatalf("snapshot: %+v, %v", saved, err)
	}
	if m := saved.Models[0]; !m.Tools || !m.Thinking || m.ContextLength != 1048576 ||
		!reflect.DeepEqual(m.ReasoningLevels, []string{"low", "high", "xhigh"}) {
		t.Fatalf("snapshot metadata is not what the server reports: %+v", m)
	}
	routeID := models.ProviderRouteID(created.ProviderID, llamaCppModelID)
	if info := manager.registry.GetModelInfo(routeID); info == nil {
		t.Fatalf("catalog is missing %s", routeID)
	}
	if _, err := manager.registry.GetService(routeID); err != nil {
		t.Fatalf("route service: %v", err)
	}

	// A duplicate (provider type, endpoint, key) is rejected.
	if _, err := manager.Create(t.Context(), input); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate: %v", err)
	}

	// A blank key keeps the saved one, and a label edit is allowed.
	input.DisplayName = "Local"
	updated, err := manager.Update(t.Context(), created.ProviderID, input)
	if err != nil || updated.DisplayName != "Local" || updated.HasAPIKey {
		t.Fatalf("label update: %+v, %v", updated, err)
	}
	// An existing connection picks up honest metadata on the next refresh,
	// with no re-add.
	if _, err := manager.Refresh(t.Context(), created.ProviderID); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	refreshed, err := database.GetModelProvider(t.Context(), created.ProviderID)
	if err != nil || len(refreshed.Models) != 1 {
		t.Fatalf("refreshed snapshot: %+v, %v", refreshed, err)
	}
	if m := refreshed.Models[0]; !m.Tools || !m.Thinking || m.ContextLength != 1048576 ||
		!reflect.DeepEqual(m.ReasoningLevels, []string{"low", "high", "xhigh"}) {
		t.Fatalf("refresh did not store honest metadata: %+v", m)
	}
}

func TestLlamaCppProviderStoresAndSendsProvidedKey(t *testing.T) {
	seen := ""
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
		if r.URL.Path == "/props" {
			fmt.Fprint(w, llamaCppPropsJSON)
			return
		}
		fmt.Fprint(w, llamaCppModelsJSON)
	}))
	defer upstream.Close()
	manager, database := testManager(t, upstream.Client())
	created, err := manager.Create(t.Context(), Input{
		ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1", APIKey: "secret", DisplayName: "Keyed",
	})
	if err != nil || !created.HasAPIKey || seen != "Bearer secret" {
		t.Fatalf("create: %+v, auth %q, %v", created, seen, err)
	}
	if _, err := manager.Update(t.Context(), created.ProviderID, Input{
		ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1", DisplayName: "Keyed",
	}); err != nil {
		t.Fatal(err)
	}
	saved, err := database.GetModelProvider(t.Context(), created.ProviderID)
	if err != nil || saved.APIKey != "secret" {
		t.Fatalf("blank key dropped the saved key: %+v, %v", saved, err)
	}
}

func TestLlamaCppProviderOriginChangeAllowedWithBlankKey(t *testing.T) {
	first := llamaCppUpstream(t, llamaCppModelsJSON, llamaCppPropsJSON)
	defer first.Close()
	second := llamaCppUpstream(t, llamaCppModelsJSON, llamaCppPropsJSON)
	defer second.Close()
	manager, database := testManager(t, first.Client())
	created, err := manager.Create(t.Context(), Input{
		ProviderType: "llama.cpp", Endpoint: first.URL + "/v1", APIKey: "secret", DisplayName: "Moved",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Update(t.Context(), created.ProviderID, Input{
		ProviderType: "llama.cpp", Endpoint: second.URL + "/v1", DisplayName: "Moved",
	}); err != nil {
		t.Fatalf("llama.cpp origin change with a blank key: %v", err)
	}
	saved, err := database.GetModelProvider(t.Context(), created.ProviderID)
	if err != nil || saved.Endpoint != second.URL+"/v1" || saved.APIKey != "secret" {
		t.Fatalf("updated connection: %+v, %v", saved, err)
	}
}
