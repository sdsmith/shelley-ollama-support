package modelproviders

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"shelley.exe.dev/db"
)

func TestOllamaDiscoveryEnrichesContextLength(t *testing.T) {
	var shows []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			if r.Header.Get("Authorization") != "Bearer secret" {
				t.Errorf("tags Authorization = %q", r.Header.Get("Authorization"))
			}
			fmt.Fprint(w, `{"models":[
				{"model":"known","capabilities":["completion"],"details":{"context_length":131072}},
				{"model":"enriched","name":"Enriched","capabilities":["completion","tools"]}
			]}`)
		case "/api/show":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			shows = append(shows, string(body))
			if r.Header.Get("Authorization") != "Bearer secret" {
				t.Errorf("show Authorization = %q", r.Header.Get("Authorization"))
			}
			fmt.Fprint(w, `{"model_info":{"gptoss.context_length":65536}}`)
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
	defer upstream.Close()
	manager := New(nil, nil, upstream.Client())
	got, err := manager.discover(t.Context(), db.ModelProvider{
		ProviderType: "ollama", Endpoint: upstream.URL + "/v1", APIKey: "secret",
	})
	want := []db.ProviderModel{
		{ID: "known", Name: "known", ContextLength: 131072},
		{ID: "enriched", Name: "Enriched", Tools: true, ContextLength: 65536},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("models = %+v, error = %v", got, err)
	}
	if !slices.Equal(shows, []string{`{"model":"enriched"}`}) {
		t.Fatalf("/api/show bodies = %q", shows)
	}
}

func TestOllamaDiscoveryAdmitsChatModels(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("discovery request path/auth = %q, %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		fmt.Fprint(w, `{"models":[
			{"name":"hf.co/unsloth/gpt-oss-20b-GGUF:Q4_K_M","model":"hf.co/unsloth/gpt-oss-20b-GGUF:Q4_K_M","capabilities":["completion","tools","thinking"],"details":{"context_length":131072}},
			{"name":"Display only","model":"display-only","capabilities":["completion"],"details":{"context_length":8192}},
			{"model":"no-name-fallback","capabilities":["completion","vision"],"details":{"context_length":4096}},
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
		{ID: "no-name-fallback", Name: "no-name-fallback", Vision: true, ContextLength: 4096},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("models = %+v, error = %v", got, err)
	}
}

func TestOllamaDiscoveryDerivesNativeRoot(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prefix string
	}{
		{"v1 base", "/"},
		{"proxied prefix", "/ollama/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case strings.TrimSuffix(tc.prefix, "/") + "/api/tags":
					fmt.Fprint(w, `{"models":[{"model":"m","capabilities":["completion"]}]}`)
				case strings.TrimSuffix(tc.prefix, "/") + "/api/show":
					fmt.Fprint(w, ollamaShowNoContext)
				default:
					t.Errorf("path = %q", r.URL.Path)
				}
			}))
			defer upstream.Close()
			manager := New(nil, nil, upstream.Client())
			if _, err := manager.discover(t.Context(), db.ModelProvider{
				ProviderType: "ollama", Endpoint: upstream.URL + tc.prefix + "v1",
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOllamaDiscoveryOmitsAuthorizationWithoutKey(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("Authorization = %q on %s, want none", got, r.URL.Path)
		}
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
	manager := New(nil, nil, upstream.Client())
	if _, err := manager.discover(t.Context(), db.ModelProvider{
		ProviderType: "ollama", Endpoint: upstream.URL + "/v1",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOllamaDiscoveryReadsModelInfoContextLength(t *testing.T) {
	for _, tc := range []struct {
		name     string
		showJSON string
		want     int64
	}{
		{"bare key", `{"model_info":{"context_length":8192}}`, 8192},
		{"family key", `{"model_info":{"gptoss.context_length":65536}}`, 65536},
		{"family key first wins", `{"model_info":{"gptoss.context_length":111,"context_length":222}}`, 111},
		{"bare key first wins", `{"model_info":{"context_length":222,"gptoss.context_length":111}}`, 222},
		{"non-integer skipped", `{"model_info":{"gptoss.context_length":"soon","context_length":8192}}`, 8192},
		{"only non-integer", `{"model_info":{"gptoss.context_length":"65536"}}`, 0},
		{"no context key", `{"model_info":{}}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := ollamaUpstream(t, `{"models":[{"model":"m","capabilities":["completion"]}]}`, tc.showJSON)
			defer upstream.Close()
			manager := New(nil, nil, upstream.Client())
			got, err := manager.discover(t.Context(), db.ModelProvider{
				ProviderType: "ollama", Endpoint: upstream.URL + "/v1", APIKey: "k",
			})
			if err != nil || len(got) != 1 || got[0].ID != "m" || got[0].ContextLength != tc.want {
				t.Fatalf("models = %+v, error = %v", got, err)
			}
		})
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

func TestOllamaDiscoveryFailsWhenShowFails(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		showJSON string
	}{
		{"http error", http.StatusBadGateway, "private upstream detail"},
		{"garbage body", http.StatusOK, `not json`},
		{"missing model_info", http.StatusOK, `{"model_id":"m"}`},
		{"model_info not an object", http.StatusOK, `{"model_info":"m"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/tags":
					fmt.Fprint(w, `{"models":[{"model":"broken-show","capabilities":["completion"]}]}`)
				case "/api/show":
					http.Error(w, tc.showJSON, tc.status)
				default:
					t.Errorf("discovery path = %q", r.URL.Path)
				}
			}))
			defer upstream.Close()
			manager := New(nil, nil, upstream.Client())
			_, err := manager.discover(t.Context(), db.ModelProvider{
				ProviderType: "ollama", Endpoint: upstream.URL + "/v1", APIKey: "k",
			})
			if !errors.Is(err, ErrDiscovery) || !strings.Contains(err.Error(), "broken-show") || strings.Contains(err.Error(), tc.showJSON) {
				t.Fatalf("error = %v, want a discovery failure naming the model without upstream detail", err)
			}
		})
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
