package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"shelley.exe.dev/db"
	"shelley.exe.dev/modelproviders"
	"shelley.exe.dev/models"
)

func TestModelProviderCheckReturnsOllamaCapabilities(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			t.Errorf("path = %q", r.URL.Path)
		}
		fmt.Fprint(w, `{"models":[{"model":"gpt-oss:20b","capabilities":["completion","tools","thinking","vision"],"details":{"context_length":131072}}]}`)
	}))
	defer upstream.Close()
	database, cleanup := db.NewTestDB(t)
	defer cleanup()
	registry, err := models.NewManager(&models.Config{DB: database})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{logger: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))}
	s.modelProviders = modelproviders.New(database, registry, upstream.Client())
	rec := httptest.NewRecorder()
	body := fmt.Sprintf(`{"provider_type":"ollama","endpoint":%q,"api_key":"","display_name":""}`, upstream.URL+"/v1")
	s.handleCheckModelProvider(rec, httptest.NewRequest(http.MethodPost, "/api/model-providers/check", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
	}
	var found []db.ProviderModel
	if err := json.Unmarshal(rec.Body.Bytes(), &found); err != nil || len(found) != 1 {
		t.Fatalf("body = %s, error = %v", rec.Body.String(), err)
	}
	want := db.ProviderModel{ID: "gpt-oss:20b", Name: "gpt-oss:20b", Tools: true, Thinking: true, Vision: true, ContextLength: 131072}
	if !reflect.DeepEqual(found[0], want) {
		t.Fatalf("model = %+v, want %+v", found[0], want)
	}
}

func TestOllamaCloudEnrichedContextReachesModelList(t *testing.T) {
	var shows []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, `{"models":[{"model":"big","capabilities":["completion"]}]}`)
		case "/api/show":
			body, _ := io.ReadAll(r.Body)
			shows = append(shows, string(body))
			fmt.Fprint(w, `{"model_info":{"gptoss.context_length":1048576}}`)
		default:
			t.Errorf("path = %q", r.URL.Path)
		}
	}))
	defer upstream.Close()
	database, cleanup := db.NewTestDB(t)
	defer cleanup()
	registry, err := models.NewManager(&models.Config{DB: database})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{db: database, llmManager: registry, logger: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))}
	s.modelProviders = modelproviders.New(database, registry, upstream.Client())
	rec := httptest.NewRecorder()
	body := fmt.Sprintf(`{"provider_type":"ollama","endpoint":%q,"api_key":"secret"}`, upstream.URL+"/v1")
	s.handleCreateModelProvider(rec, httptest.NewRequest(http.MethodPost, "/api/model-providers", strings.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	if !slices.Equal(shows, []string{`{"model":"big"}`}) {
		t.Fatalf("/api/show bodies = %q", shows)
	}
	var connection modelproviders.Connection
	if err := json.Unmarshal(rec.Body.Bytes(), &connection); err != nil {
		t.Fatal(err)
	}
	listRec := httptest.NewRecorder()
	s.handleModels(listRec, httptest.NewRequest(http.MethodGet, "/api/models", nil))
	var got []ModelInfo
	if err := json.NewDecoder(listRec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	id := models.ProviderRouteID(connection.ProviderID, "big")
	for _, m := range got {
		if m.ID != id {
			continue
		}
		if m.MaxContextTokens != 1048576 {
			t.Fatalf("route = %+v, want max context 1048576", m)
		}
		return
	}
	t.Fatalf("model list is missing %s: %s", id, listRec.Body.String())
}

func TestModelProviderHandlersWithoutManager(t *testing.T) {
	s := &Server{}
	list := httptest.NewRecorder()
	s.handleListModelProviders(list, httptest.NewRequest(http.MethodGet, "/api/model-providers", nil))
	if list.Code != http.StatusOK || strings.TrimSpace(list.Body.String()) != "[]" {
		t.Fatalf("disabled list: %d %s", list.Code, list.Body.String())
	}
	for _, handler := range []func(http.ResponseWriter, *http.Request){
		s.handleCheckModelProvider, s.handleCreateModelProvider, s.handleUpdateModelProvider, s.handleRefreshModelProvider, s.handleDeleteModelProvider,
	} {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodPost, "/api/model-providers/id", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("disabled mutation: %d %s", rec.Code, rec.Body.String())
		}
	}
}

func TestModelProviderInputAndErrorResponses(t *testing.T) {
	var logs bytes.Buffer
	s := &Server{logger: slog.New(slog.NewTextHandler(&logs, nil))}
	for _, body := range []string{`{`, `{"endpoint":"https://example","unknown":true}`, `{} {}`} {
		rec := httptest.NewRecorder()
		if _, err := decodeModelProviderInput(rec, httptest.NewRequest(http.MethodPost, "/api/model-providers", strings.NewReader(body))); err == nil {
			t.Fatalf("accepted invalid body %q", body)
		}
	}
	for _, tc := range []struct {
		err  error
		want int
	}{
		{modelproviders.ErrInvalid, http.StatusBadRequest},
		{modelproviders.ErrNotFound, http.StatusNotFound},
		{modelproviders.ErrConflict, http.StatusConflict},
		{modelproviders.ErrDuplicate, http.StatusConflict},
		{modelproviders.ErrDiscovery, http.StatusBadGateway},
		{errors.New("secret from database"), http.StatusInternalServerError},
	} {
		rec := httptest.NewRecorder()
		s.writeModelProviderError(rec, tc.err)
		if rec.Code != tc.want || bytes.Contains(rec.Body.Bytes(), []byte("secret")) {
			t.Fatalf("error %v: %d %s", tc.err, rec.Code, rec.Body.String())
		}
		if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") || strings.TrimSpace(rec.Body.String()) == "" {
			t.Fatalf("error was not plain text: %s", rec.Body.String())
		}
		if tc.want == http.StatusInternalServerError && !strings.Contains(logs.String(), "secret from database") {
			t.Fatal("internal error was not logged")
		}
	}
}
