package modelproviders

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"shelley.exe.dev/db"
)

func TestOllamaDiscoveryAdmitsChatModels(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("discovery request path/auth = %q, %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		fmt.Fprint(w, `{"models":[
			{"name":"hf.co/unsloth/gpt-oss-20b-GGUF:Q4_K_M","model":"hf.co/unsloth/gpt-oss-20b-GGUF:Q4_K_M","capabilities":["completion","tools","thinking"],"details":{"context_length":131072}},
			{"name":"Display only","model":"display-only","capabilities":["completion"],"details":{"context_length":8192}},
			{"model":"no-name-fallback","capabilities":["completion","vision"]},
			{"name":"Embedding","model":"embedding-only","capabilities":["embedding"]},
			{"name":"Duplicate","model":"display-only","capabilities":["completion","tools"]}
		]}`)
	}))
	defer upstream.Close()
	manager := New(nil, nil, upstream.Client())
	got, err := manager.discover(t.Context(), db.ModelProvider{
		ProviderType: "ollama", Endpoint: upstream.URL + "/v1", APIKey: "secret",
	})
	want := []db.ProviderModel{
		{ID: "hf.co/unsloth/gpt-oss-20b-GGUF:Q4_K_M", Name: "hf.co/unsloth/gpt-oss-20b-GGUF:Q4_K_M", Tools: true, Thinking: true, ContextLength: 131072},
		{ID: "display-only", Name: "Display only", ContextLength: 8192},
		{ID: "no-name-fallback", Name: "no-name-fallback", Vision: true},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("models = %+v, error = %v", got, err)
	}
}

func TestOllamaDiscoveryDerivesNativeRoot(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prefix   string
		wantPath string
	}{
		{"v1 base", "/v1", "/api/tags"},
		{"proxied prefix", "/ollama/v1", "/ollama/api/tags"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.wantPath {
					t.Errorf("path = %q, want %q", r.URL.Path, tc.wantPath)
				}
				fmt.Fprint(w, `{"models":[{"model":"m","capabilities":["completion"]}]}`)
			}))
			defer upstream.Close()
			manager := New(nil, nil, upstream.Client())
			if _, err := manager.discover(t.Context(), db.ModelProvider{
				ProviderType: "ollama", Endpoint: upstream.URL + tc.prefix,
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOllamaDiscoveryOmitsAuthorizationWithoutKey(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("Authorization = %q, want none", got)
		}
		fmt.Fprint(w, `{"models":[{"model":"m","capabilities":["completion"]}]}`)
	}))
	defer upstream.Close()
	manager := New(nil, nil, upstream.Client())
	if _, err := manager.discover(t.Context(), db.ModelProvider{
		ProviderType: "ollama", Endpoint: upstream.URL + "/v1",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOllamaDiscoveryRequiresCapabilities(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"models":[{"name":"broken","model":"broken-model"}]}`)
	}))
	defer upstream.Close()
	manager := New(nil, nil, upstream.Client())
	_, err := manager.discover(t.Context(), db.ModelProvider{
		ProviderType: "ollama", Endpoint: upstream.URL + "/v1", APIKey: "k",
	})
	if !errors.Is(err, ErrDiscovery) || !strings.Contains(err.Error(), "broken-model") {
		t.Fatalf("error = %v, want discovery failure naming the model", err)
	}
}

func TestOllamaDiscoveryRejectsMalformedResponses(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"invalid json", `{`},
		{"missing models", `{}`},
		{"null models", `{"models":null}`},
		{"models object", `{"models":{}}`},
		{"entry without model", `{"models":[{"capabilities":["completion"]}]}`},
		{"entry wrong type", `{"models":[{"model":42}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, tc.body)
			}))
			defer upstream.Close()
			manager := New(nil, nil, upstream.Client())
			if _, err := manager.discover(t.Context(), db.ModelProvider{
				ProviderType: "ollama", Endpoint: upstream.URL + "/v1",
			}); !errors.Is(err, ErrDiscovery) {
				t.Fatalf("error = %v, want discovery failure", err)
			}
		})
	}
}

func TestOllamaDiscoveryRejectsUpstreamErrors(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private upstream detail", http.StatusBadGateway)
	}))
	defer upstream.Close()
	manager := New(nil, nil, upstream.Client())
	_, err := manager.discover(t.Context(), db.ModelProvider{
		ProviderType: "ollama", Endpoint: upstream.URL + "/v1",
	})
	if !errors.Is(err, ErrDiscovery) || strings.Contains(err.Error(), "private upstream detail") {
		t.Fatalf("error = %v", err)
	}
}
