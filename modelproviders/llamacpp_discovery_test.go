package modelproviders

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"shelley.exe.dev/db"
)

func TestLlamaCppDiscoveryStoresHonestMetadata(t *testing.T) {
	var propsRequests, modelsRequests int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			modelsRequests++
			fmt.Fprint(w, llamaCppModelsJSON)
		case "/props":
			propsRequests++
			fmt.Fprint(w, llamaCppPropsJSON)
		default:
			t.Errorf("discovery path = %q", r.URL.Path)
		}
	}))
	defer upstream.Close()
	manager := New(nil, nil, upstream.Client())
	got, err := manager.discover(t.Context(), db.ModelProvider{
		ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1",
	})
	// The redundant meta.n_ctx (999) on /v1/models is ignored; /props is the
	// single source.
	want := []db.ProviderModel{{
		ID: "/models/qwen2.gguf", Name: "/models/qwen2.gguf",
		Tools: true, Thinking: true, ContextLength: 1048576,
		ReasoningLevels: []string{"low", "high", "xhigh"},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("models = %+v, error = %v", got, err)
	}
	if modelsRequests != 1 || propsRequests != 1 {
		t.Fatalf("requests: /v1/models x%d, /props x%d", modelsRequests, propsRequests)
	}
}

func TestLlamaCppDiscoveryDegradesWhenPropsHasNoContext(t *testing.T) {
	// A readable /props with caps but no nested n_ctx degrades to unknown
	// (0), the pre-existing graceful path. A top-level n_ctx is not read.
	for _, props := range []string{
		`{"chat_template_caps":{}}`,
		`{"chat_template_caps":{},"n_ctx":4096}`,
		`{"chat_template_caps":{},"default_generation_settings":{"n_ctx":"soon"}}`,
	} {
		t.Run(props, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/models":
					fmt.Fprint(w, llamaCppModelsJSON)
				case "/props":
					fmt.Fprint(w, props)
				default:
					t.Errorf("discovery path = %q", r.URL.Path)
				}
			}))
			defer upstream.Close()
			manager := New(nil, nil, upstream.Client())
			got, err := manager.discover(t.Context(), db.ModelProvider{
				ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1",
			})
			want := []db.ProviderModel{{ID: "/models/qwen2.gguf", Name: "/models/qwen2.gguf"}}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("models = %+v, error = %v", got, err)
			}
		})
	}
}

func TestLlamaCppDiscoveryFailsWhenPropsUnreadable(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"non-2xx", http.StatusBadGateway, "private upstream detail"},
		{"malformed", http.StatusOK, `not json`},
		{"caps-less", http.StatusOK, `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/models":
					fmt.Fprint(w, llamaCppModelsJSON)
				case "/props":
					http.Error(w, tc.body, tc.status)
				}
			}))
			defer upstream.Close()
			manager := New(nil, nil, upstream.Client())
			_, err := manager.discover(t.Context(), db.ModelProvider{
				ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1",
			})
			if err == nil || !strings.Contains(err.Error(), "upgrade llama.cpp server") ||
				!strings.Contains(err.Error(), upstream.URL+"/v1") {
				t.Fatalf("error = %v, want endpoint-naming upgrade error", err)
			}
		})
	}
	t.Run("unreachable", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/models":
				fmt.Fprint(w, llamaCppModelsJSON)
			case "/props":
				// Drop the connection without answering: unreachable /props.
				hj, _ := w.(http.Hijacker)
				conn, _, err := hj.Hijack()
				if err != nil {
					t.Error(err)
				}
				conn.Close()
			}
		}))
		defer upstream.Close()
		manager := New(nil, nil, upstream.Client())
		_, err := manager.discover(t.Context(), db.ModelProvider{
			ProviderType: "llama.cpp", Endpoint: upstream.URL + "/v1",
		})
		if err == nil || !strings.Contains(err.Error(), "upgrade llama.cpp server") {
			t.Fatalf("error = %v, want upgrade-naming error", err)
		}
	})
}

func TestLlamaCppDiscoveryOmitsAuthorizationWithoutKey(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("Authorization = %q on %s, want none", got, r.URL.Path)
		}
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, llamaCppModelsJSON)
		case "/props":
			fmt.Fprint(w, llamaCppPropsJSON)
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
			fmt.Fprint(w, llamaCppModelsJSON)
		case "/props":
			fmt.Fprint(w, llamaCppPropsJSON)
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

const llamaCppModelID = "/models/qwen2.gguf"

// Captured live wire shape (reference server, 2026-12-25): /v1/models carries
// a standard data array whose entries have id (the GGUF path) plus a
// redundant meta.n_ctx, and a non-standard models mirror with no id. The
// mirror and meta.n_ctx are ignored; /props is the single source of metadata.
const (
	llamaCppModelsJSON = `{"models":[{"name":"/models/qwen2.gguf","model":"/models/qwen2.gguf"}],"object":"list","data":[{"id":"/models/qwen2.gguf","aliases":[],"tags":[""],"object":"model","architecture":"qwen2","created":1766700000,"owned_by":"llama.cpp","meta":{"n_ctx":999}}]}`
	llamaCppPropsJSON  = `{"default_generation_settings":{"params":{"temperature":0.8,"top_k":40,"top_p":0.95,"n_predict":-1},"n_ctx":1048576},"total_slots":4,"model_path":"/models/qwen2.gguf","modalities":{"vision":false,"video":false,"audio":false},"chat_template_caps":{"supports_tools":true,"supports_tool_calls":true,"supports_parallel_tool_calls":true,"supports_object_arguments":false,"supports_system_role":true,"supports_typed_content":true,"supports_preserve_reasoning":false,"supports_string_content":true,"supports_reasoning_effort":true,"reasoning_effort_levels":["low","high","xhigh"],"reasoning_effort_rejected":["minimal","medium","max"]}}`
)

func TestParseLlamaCppPropsReadsLiveCapture(t *testing.T) {
	got, err := parseLlamaCppProps([]byte(llamaCppPropsJSON))
	if err != nil {
		t.Fatal(err)
	}
	want := llamaCppCaps{
		Tools: true, Thinking: true,
		ContextLength:   1048576,
		ReasoningLevels: []string{"low", "high", "xhigh"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("props = %+v, want %+v", got, want)
	}
}

func TestParseLlamaCppPropsReadsNestedNCTXOnly(t *testing.T) {
	// The top-level n_ctx of the original bug is an unverified guess and must
	// not be read; only default_generation_settings.n_ctx counts.
	got, err := parseLlamaCppProps([]byte(`{"n_ctx":4096,"chat_template_caps":{}}`))
	if err != nil || got.ContextLength != 0 {
		t.Errorf("top-level n_ctx: props = %+v, error = %v", got, err)
	}
	got, err = parseLlamaCppProps([]byte(`{"default_generation_settings":{"n_ctx":4096},"chat_template_caps":{}}`))
	if err != nil || got.ContextLength != 4096 {
		t.Errorf("nested n_ctx: props = %+v, error = %v", got, err)
	}
}

func TestParseLlamaCppPropsDegradesWhenNCTXMissingOrNonInteger(t *testing.T) {
	for _, body := range []string{
		`{"chat_template_caps":{}}`,
		`{"default_generation_settings":{"params":{}},"chat_template_caps":{}}`,
		`{"default_generation_settings":{"n_ctx":"soon"},"chat_template_caps":{}}`,
	} {
		got, err := parseLlamaCppProps([]byte(body))
		if err != nil || got.ContextLength != 0 {
			t.Errorf("body %s: props = %+v, error = %v", body, got, err)
		}
	}
}

func TestParseLlamaCppPropsFailsWhenCapsMissingOrMalformed(t *testing.T) {
	for _, body := range []string{
		`not json`,
		`{}`,
		`{"default_generation_settings":{"n_ctx":4096},"modalities":{"vision":true}}`,
		`{"chat_template_caps":null}`,
	} {
		if _, err := parseLlamaCppProps([]byte(body)); err == nil {
			t.Errorf("body %s: parsing succeeded, want failure", body)
		}
	}
}

func TestParseLlamaCppPropsFiltersReasoningLevels(t *testing.T) {
	// Unknown names are dropped; reasoning_effort_rejected is ignored;
	// Thinking stays true even when no levels are advertised.
	got, err := parseLlamaCppProps([]byte(`{"chat_template_caps":{"supports_reasoning_effort":true,"reasoning_effort_levels":["low","banana","high","low"],"reasoning_effort_rejected":["high"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Thinking || !reflect.DeepEqual(got.ReasoningLevels, []string{"low", "high"}) {
		t.Errorf("props = %+v", got)
	}
	got, err = parseLlamaCppProps([]byte(`{"chat_template_caps":{"supports_reasoning_effort":true}}`))
	if err != nil || !got.Thinking || len(got.ReasoningLevels) != 0 {
		t.Errorf("levels-less caps: props = %+v, error = %v", got, err)
	}
}

func TestParseLlamaCppPropsReadsVisionModality(t *testing.T) {
	got, err := parseLlamaCppProps([]byte(`{"chat_template_caps":{},"modalities":{"vision":true,"video":true}}`))
	if err != nil || !got.Vision {
		t.Errorf("props = %+v, error = %v", got, err)
	}
}
