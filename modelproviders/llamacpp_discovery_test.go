package modelproviders

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"shelley.exe.dev/db"
)

func TestLlamaCppDiscoveryEnrichesContextLengthFromProps(t *testing.T) {
	var propsRequests, modelsRequests int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			modelsRequests++
			fmt.Fprint(w, `{"data":[{"id":"qwen2.gguf"}]}`)
		case "/props":
			propsRequests++
			fmt.Fprint(w, `{"n_ctx":4096}`)
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
	defer upstream.Close()
	manager := New(nil, nil, upstream.Client())
	got, err := manager.discover(t.Context(), db.ModelProvider{
		ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1",
	})
	want := []db.ProviderModel{{ID: "qwen2.gguf", Name: "qwen2.gguf", ContextLength: 4096}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("models = %+v, error = %v", got, err)
	}
	if modelsRequests != 1 || propsRequests != 1 {
		t.Fatalf("requests: /v1/models x%d, /props x%d", modelsRequests, propsRequests)
	}
}

func TestLlamaCppDiscoveryDegradesWhenPropsHasNoContext(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"props response omits n_ctx", http.StatusOK, `{}`},
		{"no n_ctx", http.StatusOK, `{"model_path":"/models/x.gguf"}`},
		{"non-integer n_ctx", http.StatusOK, `{"n_ctx":"soon"}`},
		{"http error", http.StatusBadGateway, "private upstream detail"},
		{"garbage body", http.StatusOK, `not json`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/models":
					fmt.Fprint(w, `{"data":[{"id":"qwen2.gguf"}]}`)
				case "/props":
					http.Error(w, tc.body, tc.status)
				default:
					t.Errorf("discovery path = %q", r.URL.Path)
				}
			}))
			defer upstream.Close()
			manager := New(nil, nil, upstream.Client())
			got, err := manager.discover(t.Context(), db.ModelProvider{
				ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1", APIKey: "k",
			})
			want := []db.ProviderModel{{ID: "qwen2.gguf", Name: "qwen2.gguf"}}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("models = %+v, error = %v", got, err)
			}
		})
	}
}

func TestLlamaCppDiscoveryOmitsAuthorizationWithoutKey(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("Authorization = %q on %s, want none", got, r.URL.Path)
		}
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"qwen2.gguf"}]}`)
		case "/props":
			fmt.Fprint(w, `{"n_ctx":4096}`)
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
	defer upstream.Close()
	manager := New(nil, nil, upstream.Client())
	if _, err := manager.discover(t.Context(), db.ModelProvider{
		ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLlamaCppDiscoverySendsProvidedKey(t *testing.T) {
	var seen []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"qwen2.gguf"}]}`)
		case "/props":
			fmt.Fprint(w, `{"n_ctx":4096}`)
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
	defer upstream.Close()
	manager := New(nil, nil, upstream.Client())
	if _, err := manager.discover(t.Context(), db.ModelProvider{
		ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1", APIKey: "secret",
	}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || seen[0] != "Bearer secret" || seen[1] != "Bearer secret" {
		t.Fatalf("auth headers = %q", seen)
	}
}

func TestLlamaCppDiscoveryFailsWhenModelsListFails(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/props" {
			t.Errorf("discovery probed /props after a failed /v1/models")
		}
		http.Error(w, "private upstream detail", http.StatusBadGateway)
	}))
	defer upstream.Close()
	manager := New(nil, nil, upstream.Client())
	_, err := manager.discover(t.Context(), db.ModelProvider{
		ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1",
	})
	if err == nil {
		t.Fatal("discovery succeeded against a failing upstream")
	}
}
