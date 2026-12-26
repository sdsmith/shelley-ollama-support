package modelproviders

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"shelley.exe.dev/db"
	"shelley.exe.dev/llm"
	"shelley.exe.dev/models"
)

// probeTimeout bounds the cloud key probe with the same window as
// discoveryTimeout today, named apart so a future divergence is visible.
const (
	discoveryTimeout    = 30 * time.Second
	probeTimeout        = 30 * time.Second
	discoveryBodyLimit  = 4 << 20
	discoveryPageLimit  = 50
	discoveryModelLimit = 10000
)

func discoveryFailure(message string) error {
	return fmt.Errorf("%w: %s", ErrDiscovery, message)
}

// upstreamClient is the client every request the manager sends upstream
// shares: redirects are answered as-is, never followed, so credentials do not
// leak onward and every upstream status is seen raw.
func (m *Manager) upstreamClient() http.Client {
	client := *m.httpc
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return client
}

func (m *Manager) discover(ctx context.Context, p db.ModelProvider) ([]db.ProviderModel, error) {
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	client := m.upstreamClient()
	base, _ := url.Parse(p.Endpoint) // candidate canonicalized this before discovery
	cursorParam := "after"
	if p.ProviderType == "anthropic" {
		cursorParam = "after_id"
	} else if isGeminiProvider(p.ProviderType) {
		cursorParam = "pageToken"
	}
	bodyLeft := int64(discoveryBodyLimit)
	if p.ProviderType == "ollama" {
		return discoverOllama(ctx, &client, p, &bodyLeft)
	}
	result := []db.ProviderModel{}
	seenIDs := make(map[string]bool)
	seenCursors := make(map[string]bool)
	cursor := ""
	for page := 0; page < discoveryPageLimit; page++ {
		target := *base
		target.Path = strings.TrimRight(base.Path, "/") + "/models"
		target.RawPath = ""
		if cursor != "" {
			query := target.Query()
			query.Set(cursorParam, cursor)
			target.RawQuery = query.Encode()
		}
		items, hasMore, lastID, err := fetchModelPage(ctx, &client, p.ProviderType, target.String(), p.APIKey, &bodyLeft)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if seenIDs[item.ID] {
				continue
			}
			seenIDs[item.ID] = true
			if len(seenIDs) > discoveryModelLimit {
				return nil, discoveryFailure("model limit exceeded")
			}
			if admitGenericModel(p, item.ID) {
				result = append(result, item)
			}
		}
		if !hasMore {
			break
		}
		if lastID == "" || seenCursors[lastID] {
			return nil, discoveryFailure("invalid pagination cursor")
		}
		seenCursors[lastID] = true
		cursor = lastID
	}
	if p.ProviderType == "llama.cpp" && len(result) > 0 {
		// llama-server reports one server-wide metadata document: one /props
		// probe covers every listed model, and it is the single source of
		// capabilities and context length.
		caps, err := probeLlamaCppProps(ctx, &client, p, &bodyLeft)
		if err != nil {
			return nil, err
		}
		for i := range result {
			result[i].Tools = caps.Tools
			result[i].Thinking = caps.Thinking
			result[i].Vision = caps.Vision
			result[i].ContextLength = caps.ContextLength
			result[i].ReasoningLevels = caps.ReasoningLevels
		}
	}
	return result, nil
}

func fetchModelPage(ctx context.Context, client *http.Client, providerType, target, key string, bodyLeft *int64) ([]db.ProviderModel, bool, string, error) {
	var header http.Header
	switch {
	case providerType == "anthropic":
		header = http.Header{"x-api-key": []string{key}, "anthropic-version": []string{"2023-06-01"}}
	case isGeminiProvider(providerType):
		header = http.Header{"x-goog-api-key": []string{key}}
	default:
		if key != "" {
			header = http.Header{"Authorization": []string{"Bearer " + key}}
		}
	}
	body, err := fetchDiscoveryHeader(ctx, client, target, header, bodyLeft)
	if err != nil {
		return nil, false, "", err
	}
	if isGeminiProvider(providerType) {
		return parseGeminiModelPage(body)
	}

	var (
		data    json.RawMessage
		hasMore bool
		lastID  string
	)
	if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 && trimmed[0] == '[' {
		// Bare-array shape: some OpenAI-compatible servers answer /models
		// with a plain array instead of the {"data": [...]} envelope.
		data = trimmed
	} else {
		var envelope struct {
			Data    json.RawMessage `json:"data"`
			HasMore bool            `json:"has_more"`
			LastID  string          `json:"last_id"`
		}
		if json.Unmarshal(body, &envelope) != nil {
			return nil, false, "", discoveryFailure("malformed provider response")
		}
		data, hasMore, lastID = bytes.TrimSpace(envelope.Data), envelope.HasMore, envelope.LastID
	}
	if len(data) == 0 || data[0] != '[' {
		return nil, false, "", discoveryFailure("provider response data must be an array")
	}
	var entries []json.RawMessage
	if json.Unmarshal(data, &entries) != nil || entries == nil {
		return nil, false, "", discoveryFailure("provider response data must be an array")
	}
	items := make([]db.ProviderModel, 0, len(entries))
	for _, entry := range entries {
		var model struct {
			ID          string          `json:"id"`
			Name        json.RawMessage `json:"name"`
			DisplayName json.RawMessage `json:"display_name"`
		}
		if len(bytes.TrimSpace(entry)) == 0 || bytes.TrimSpace(entry)[0] != '{' || json.Unmarshal(entry, &model) != nil || strings.TrimSpace(model.ID) == "" {
			return nil, false, "", discoveryFailure("provider response contains an invalid model")
		}
		rawName := model.Name
		if providerType == "anthropic" {
			rawName = model.DisplayName
		}
		var name string
		_ = json.Unmarshal(rawName, &name)
		if name == "" {
			name = model.ID
		}
		items = append(items, db.ProviderModel{ID: model.ID, Name: name})
	}
	return items, hasMore, lastID, nil
}

// discoverOllama uses Ollama's native model list: the stored endpoint is the
// OpenAI-compatible /v1 base, so the native root is that base without /v1.
// Context lengths the list does not report are enriched through /api/show.
func discoverOllama(ctx context.Context, client *http.Client, p db.ModelProvider, bodyLeft *int64) ([]db.ProviderModel, error) {
	target := strings.TrimSuffix(strings.TrimRight(p.Endpoint, "/"), "/v1") + "/api/tags"
	body, err := fetchOllamaTags(ctx, client, target, p.APIKey, bodyLeft)
	if err != nil {
		return nil, err
	}
	var page struct {
		Models json.RawMessage `json:"models"`
	}
	if json.Unmarshal(body, &page) != nil || len(bytes.TrimSpace(page.Models)) == 0 {
		return nil, discoveryFailure("malformed Ollama response")
	}
	var entries []json.RawMessage
	if json.Unmarshal(page.Models, &entries) != nil || entries == nil {
		return nil, discoveryFailure("malformed Ollama response")
	}
	result := []db.ProviderModel{}
	seen := make(map[string]bool)
	for _, raw := range entries {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			return nil, discoveryFailure("malformed Ollama response")
		}
		var entry struct {
			Name         string    `json:"name"`
			Model        string    `json:"model"`
			Capabilities *[]string `json:"capabilities"`
			Details      struct {
				ContextLength int64 `json:"context_length"`
			} `json:"details"`
		}
		if json.Unmarshal(raw, &entry) != nil || entry.Model == "" {
			return nil, discoveryFailure("Ollama response contains a model without a model name")
		}
		if entry.Capabilities == nil {
			return nil, discoveryFailure(fmt.Sprintf("Ollama at %s reported model %q without capabilities; upgrade Ollama", p.Endpoint, entry.Model))
		}
		if seen[entry.Model] {
			continue
		}
		seen[entry.Model] = true
		capabilities := *entry.Capabilities
		if !slices.Contains(capabilities, "completion") {
			continue
		}
		name := entry.Name
		if name == "" {
			name = entry.Model
		}
		item := db.ProviderModel{
			ID: entry.Model, Name: name,
			Tools:         slices.Contains(capabilities, "tools"),
			Thinking:      slices.Contains(capabilities, "thinking"),
			Vision:        slices.Contains(capabilities, "vision"),
			ContextLength: entry.Details.ContextLength,
		}
		if item.ContextLength == 0 {
			length, ok, err := enrichOllamaContext(ctx, client, p, entry.Model, bodyLeft)
			if err != nil {
				return nil, err
			}
			if ok {
				item.ContextLength = length
			}
		}
		result = append(result, item)
	}
	return result, nil
}

// enrichOllamaContext discovers the context length of a model that the native
// model list did not report: one POST <native-root>/api/show, whose
// model_info names the context length. Any failure fails the whole discovery
// with an error naming the model, like the missing-capabilities check.
func enrichOllamaContext(ctx context.Context, client *http.Client, p db.ModelProvider, model string, bodyLeft *int64) (int64, bool, error) {
	fail := func() error {
		return discoveryFailure(fmt.Sprintf("Ollama at %s did not report the context length of %q", p.Endpoint, model))
	}
	payload, _ := json.Marshal(map[string]string{"model": model})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimSuffix(strings.TrimRight(p.Endpoint, "/"), "/v1")+"/api/show",
		bytes.NewReader(payload))
	if err != nil {
		return 0, false, fail()
	}
	req.Header.Set("Content-Type", "application/json")
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, false, fail()
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, false, fail()
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, *bodyLeft+1))
	if err != nil {
		return 0, false, fail()
	}
	if int64(len(body)) > *bodyLeft {
		return 0, false, fail()
	}
	*bodyLeft -= int64(len(body))
	length, ok, err := modelInfoContextLength(body)
	if err != nil {
		return 0, false, fail()
	}
	return length, ok, nil
}

// probeOllamaCloudKey validates a cloud connection's key the way the first
// chat message would: one minimal request through the adapter a chat uses —
// a one-word message capped to one output token, addressed to an admitted
// model. A client error status is the key's verdict and fails with an
// unauthorized discovery error naming ollama.com; any other probe failure
// fails the Check without echoing the upstream response.
func probeOllamaCloudKey(ctx context.Context, client http.Client, p db.ModelProvider, model db.ProviderModel) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	status := 0
	client.Transport = probeRoundTripper{base: client.Transport, status: &status}
	service := models.NewService(models.ServiceConfig{
		APIType: models.APITypeOllama, URL: p.Endpoint, APIKey: p.APIKey, HTTPC: &client,
		Model: model.ID, SupportsImages: model.Vision,
		DisableReasoning: !model.Thinking, MaxTokens: 1,
	})
	_, err := service.Do(ctx, &llm.Request{Messages: []llm.Message{llm.UserStringMessage("hi")}})
	if err == nil {
		return nil
	}
	host := sourceLabel(p.Endpoint)
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return discoveryFailure(fmt.Sprintf("Ollama Cloud at %s rejected the API key for model %q", host, model.ID))
	}
	return discoveryFailure(fmt.Sprintf("Ollama Cloud at %s failed the API key probe for model %q", host, model.ID))
}

// probeRoundTripper forwards to base and remembers the latest response's
// status, so the probe can classify the chat request's verdict by the HTTP
// status the adapter error reduces to text. Its response body is capped at
// discoveryBodyLimit like every discovery read. A truncation surfaces as the
// adapter's decode error and fails the probe with the generic verdict.
type probeRoundTripper struct {
	base   http.RoundTripper
	status *int
}

func (rt probeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if rt.base == nil {
		rt.base = http.DefaultTransport
	}
	resp, err := rt.base.RoundTrip(req)
	if err == nil {
		*rt.status = resp.StatusCode
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.LimitReader(resp.Body, discoveryBodyLimit), resp.Body}
	}
	return resp, err
}

// modelInfoContextLength returns the first integer context_length in an
// /api/show response's model_info, matching the bare context_length key or
// the family-keyed <family>.context_length form; document order decides and
// a non-integer value counts as absent.
func modelInfoContextLength(body []byte) (int64, bool, error) {
	malformed := fmt.Errorf("malformed Ollama show response")
	var show struct {
		ModelInfo json.RawMessage `json:"model_info"`
	}
	if json.Unmarshal(body, &show) != nil || len(bytes.TrimSpace(show.ModelInfo)) == 0 {
		return 0, false, malformed
	}
	dec := json.NewDecoder(bytes.NewReader(show.ModelInfo))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return 0, false, malformed
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return 0, false, malformed
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return 0, false, malformed
		}
		name, _ := key.(string)
		if name != "context_length" && !strings.HasSuffix(name, ".context_length") {
			continue
		}
		var length int64
		if json.Unmarshal(value, &length) == nil {
			return length, true, nil
		}
	}
	return 0, false, nil
}

func fetchOllamaTags(ctx context.Context, client *http.Client, target, key string, bodyLeft *int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, discoveryFailure("request could not be created")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, discoveryFailure("discovery canceled or timed out")
		}
		return nil, discoveryFailure("request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, discoveryFailure(fmt.Sprintf("provider returned HTTP %d", resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, *bodyLeft+1))
	if err != nil {
		return nil, discoveryFailure("response could not be read")
	}
	if int64(len(body)) > *bodyLeft {
		return nil, discoveryFailure("response body limit exceeded")
	}
	*bodyLeft -= int64(len(body))
	return body, nil
}

func parseGeminiModelPage(body []byte) ([]db.ProviderModel, bool, string, error) {
	var page struct {
		Models []struct {
			Name                       string   `json:"name"`
			DisplayName                string   `json:"displayName"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
		NextPageToken string `json:"nextPageToken"`
	}
	if json.Unmarshal(body, &page) != nil || page.Models == nil {
		return nil, false, "", discoveryFailure("malformed Gemini model response")
	}
	items := make([]db.ProviderModel, 0, len(page.Models))
	for _, model := range page.Models {
		id, ok := strings.CutPrefix(model.Name, "models/")
		if !ok || strings.TrimSpace(id) == "" {
			return nil, false, "", discoveryFailure("provider response contains an invalid model")
		}
		if slices.Contains(model.SupportedGenerationMethods, "generateContent") {
			items = append(items, db.ProviderModel{ID: id, Name: model.DisplayName})
		}
	}
	return items, page.NextPageToken != "", page.NextPageToken, nil
}

// fetchDiscoveryHeader GETs one discovery target with the given credential
// header (nil when the provider needs none or the credential is blank, so no
// Authorization header is sent at all) and reads its body under the shared
// budget.
func fetchDiscoveryHeader(ctx context.Context, client *http.Client, target string, header http.Header, bodyLeft *int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, discoveryFailure("request could not be created")
	}
	req.Header = header
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, discoveryFailure("discovery canceled or timed out")
		}
		return nil, discoveryFailure("request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, discoveryFailure(fmt.Sprintf("provider returned HTTP %d", resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, *bodyLeft+1))
	if err != nil {
		return nil, discoveryFailure("response could not be read")
	}
	if int64(len(body)) > *bodyLeft {
		return nil, discoveryFailure("response body limit exceeded")
	}
	*bodyLeft -= int64(len(body))
	return body, nil
}

// admitGenericModel reports whether a model from the generic /models fetch may
// become a route. llama.cpp admits every listed model — its upstream reports
// its own metadata — while catalog-backed types must resolve in the catalog.
func admitGenericModel(p db.ModelProvider, upstreamID string) bool {
	if p.ProviderType == "llama.cpp" {
		return true
	}
	return models.ProviderModelEligible(p.Endpoint, upstreamID)
}

// nativeRoot is the native root (no /v1) of a saved OpenAI-compatible base.
// Stored local-server bases canonically end in /v1, so this only strips that
// final path segment.
func nativeRoot(endpoint string) string {
	u, _ := url.Parse(endpoint)
	u.Path = strings.TrimSuffix(u.Path, "/v1")
	u.RawPath = ""
	return u.String()
}

// llamaCppCaps is the honest metadata a llama.cpp /props document reports.
// Capability fields are plain booleans: discovery hard-fails when /props
// cannot be read, so a successful read always observes them.
type llamaCppCaps struct {
	Tools           bool
	Thinking        bool
	Vision          bool
	ContextLength   int64
	ReasoningLevels []string
}

// parseLlamaCppProps is the pure reading of a /props response body, against
// the captured live wire shape:
//
//   - context length comes from default_generation_settings.n_ctx only — the
//     nested location the live wire actually uses. A top-level n_ctx is an
//     unverified guess and is not read. A readable /props without n_ctx
//     degrades to 0 (unknown).
//   - chat_template_caps maps supports_tools → Tools, supports_reasoning_effort
//     → Thinking (levels or not), reasoning_effort_levels → ReasoningLevels
//     (parsed through the thinking-level parser, unknown names dropped);
//     reasoning_effort_rejected is ignored (redundant given the explicit list).
//   - modalities.vision → Vision.
//
// It fails on malformed JSON or a missing chat_template_caps: the llama.cpp
// provider type is defined by a server that reports its own metadata.
func parseLlamaCppProps(body []byte) (llamaCppCaps, error) {
	var props struct {
		DefaultGenerationSettings struct {
			NCTX json.RawMessage `json:"n_ctx"`
		} `json:"default_generation_settings"`
		ChatTemplateCaps *struct {
			SupportsTools           bool     `json:"supports_tools"`
			SupportsReasoningEffort bool     `json:"supports_reasoning_effort"`
			ReasoningEffortLevels   []string `json:"reasoning_effort_levels"`
		} `json:"chat_template_caps"`
		Modalities struct {
			Vision bool `json:"vision"`
		} `json:"modalities"`
	}
	if json.Unmarshal(body, &props) != nil {
		return llamaCppCaps{}, fmt.Errorf("malformed /props response")
	}
	caps := props.ChatTemplateCaps
	if caps == nil {
		return llamaCppCaps{}, fmt.Errorf("/props response has no chat_template_caps")
	}
	out := llamaCppCaps{
		Tools:    caps.SupportsTools,
		Thinking: caps.SupportsReasoningEffort,
		Vision:   props.Modalities.Vision,
	}
	if n, err := strconv.ParseInt(string(bytes.TrimSpace(props.DefaultGenerationSettings.NCTX)), 10, 64); err == nil {
		out.ContextLength = n
	}
	for _, name := range caps.ReasoningEffortLevels {
		level := llm.ParseThinkingLevel(name)
		if level == llm.ThinkingLevelDefault || level.Name() != name {
			continue
		}
		if !slices.Contains(out.ReasoningLevels, name) {
			out.ReasoningLevels = append(out.ReasoningLevels, name)
		}
	}
	return out, nil
}

// probeLlamaCppProps GETs <native-root>/props and reads the server's own
// metadata. Unreachable, non-2xx, malformed, and caps-less /props all fail
// discovery with an error naming the endpoint and telling the user to upgrade
// llama.cpp server — the same posture as ollama's missing-capabilities error.
func probeLlamaCppProps(ctx context.Context, client *http.Client, p db.ModelProvider, bodyLeft *int64) (llamaCppCaps, error) {
	var header http.Header
	if p.APIKey != "" {
		header = http.Header{"Authorization": []string{"Bearer " + p.APIKey}}
	}
	target := nativeRoot(p.Endpoint) + "/props"
	fail := func(cause string) error {
		return discoveryFailure(fmt.Sprintf("llama.cpp at %s did not report capabilities at %s (%s); upgrade llama.cpp server", p.Endpoint, target, cause))
	}
	body, err := fetchDiscoveryHeader(ctx, client, target, header, bodyLeft)
	if err != nil {
		return llamaCppCaps{}, fail(err.Error())
	}
	caps, err := parseLlamaCppProps(body)
	if err != nil {
		return llamaCppCaps{}, fail(err.Error())
	}
	return caps, nil
}
