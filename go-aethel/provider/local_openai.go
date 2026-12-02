// STATUS: DIAMANT VGT SUPREME
package provider

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	defaultOllamaBaseURL  = "http://127.0.0.1:11434"
	localOpenAICacheTTL   = 5 * time.Second
	localOpenAIProbeLimit = 500 * time.Millisecond
)

var (
	localCfgMu        sync.RWMutex
	configuredOllama  = defaultOllamaBaseURL
	configuredOpenAI  string
	configuredOpenAIK string

	localOpenAICacheMu sync.Mutex
	localOpenAICacheAt time.Time
	localOpenAICached  []ModelSpec
	localOpenAICacheOK bool
)

// ConfigureLocalEndpoints updates the operator-configured Ollama and local
// OpenAI-compatible inference base URLs and clears discovery caches.
func ConfigureLocalEndpoints(ollamaURL, localOpenAIURL, localOpenAIKey string) {
	ollamaURL = strings.TrimRight(strings.TrimSpace(ollamaURL), "/")
	if ollamaURL == "" {
		ollamaURL = defaultOllamaBaseURL
	}
	localOpenAIURL = strings.TrimRight(strings.TrimSpace(localOpenAIURL), "/")
	localOpenAIKey = strings.TrimSpace(localOpenAIKey)

	localCfgMu.Lock()
	configuredOllama = ollamaURL
	configuredOpenAI = localOpenAIURL
	configuredOpenAIK = localOpenAIKey
	localCfgMu.Unlock()

	InvalidateLocalModelCaches()
}

// InvalidateLocalModelCaches drops short-lived local model discovery caches.
func InvalidateLocalModelCaches() {
	ollamaCacheMu.Lock()
	ollamaCacheOK = false
	ollamaCacheModels = nil
	ollamaSpecCache = map[string]ModelSpec{}
	ollamaCacheMu.Unlock()

	localOpenAICacheMu.Lock()
	localOpenAICacheOK = false
	localOpenAICached = nil
	localOpenAICacheMu.Unlock()
}

// ConfiguredOllamaURL returns the active Ollama base URL (default http://127.0.0.1:11434).
func ConfiguredOllamaURL() string {
	localCfgMu.RLock()
	defer localCfgMu.RUnlock()
	if configuredOllama == "" {
		return defaultOllamaBaseURL
	}
	return configuredOllama
}

// OllamaChatCompletionsURL returns the OpenAI-compatible chat endpoint for Ollama.
func OllamaChatCompletionsURL() string {
	return ConfiguredOllamaURL() + "/v1/chat/completions"
}

// ConfiguredLocalOpenAI returns the active operator-configured local OpenAI-compatible base URL & API key.
func ConfiguredLocalOpenAI() (string, string) {
	localCfgMu.RLock()
	defer localCfgMu.RUnlock()
	return configuredOpenAI, configuredOpenAIK
}

// LocalOpenAIChatCompletionsURL returns the /chat/completions endpoint for the configured local OpenAI server.
func LocalOpenAIChatCompletionsURL() string {
	base, _ := ConfiguredLocalOpenAI()
	if base == "" {
		return ""
	}
	return openAIEndpointPath(base, "/chat/completions")
}

func LocalOpenAIModelsURL() string {
	base, _ := ConfiguredLocalOpenAI()
	if base == "" {
		return ""
	}
	return openAIEndpointPath(base, "/models")
}

func openAIEndpointPath(base, suffix string) string {
	trimmed := strings.TrimRight(base, "/")
	if strings.HasSuffix(trimmed, "/v1") || strings.Contains(trimmed, "/v1/") {
		return trimmed + suffix
	}
	return trimmed + "/v1" + suffix
}

func localHTTPClient(rawURL string, timeout time.Duration) *http.Client {
	parsed, err := url.Parse(rawURL)
	if err == nil && (strings.EqualFold(parsed.Hostname(), "localhost") || parsed.Hostname() == "127.0.0.1") {
		port := parsed.Port()
		if port == "" {
			if strings.EqualFold(parsed.Scheme, "https") {
				port = "443"
			} else {
				port = "80"
			}
		}
		targetAddr := net.JoinHostPort("127.0.0.1", port)
		return &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					d := net.Dialer{Timeout: timeout}
					return d.DialContext(ctx, "tcp4", targetAddr)
				},
				DisableKeepAlives: true,
			},
		}
	}
	return &http.Client{Timeout: timeout}
}

// GetLocalOpenAIModels discovers models from an operator-configured OpenAI-compatible server.
func GetLocalOpenAIModels() []map[string]interface{} {
	baseURL, apiKey := ConfiguredLocalOpenAI()
	if baseURL == "" {
		return nil
	}

	localOpenAICacheMu.Lock()
	if localOpenAICacheOK && time.Since(localOpenAICacheAt) < localOpenAICacheTTL {
		specs := append([]ModelSpec(nil), localOpenAICached...)
		localOpenAICacheMu.Unlock()
		return publicModelPayload(specs)
	}
	localOpenAICacheMu.Unlock()

	specs := probeLocalOpenAIModels(baseURL, apiKey)

	localOpenAICacheMu.Lock()
	localOpenAICached = append([]ModelSpec(nil), specs...)
	localOpenAICacheAt = time.Now()
	localOpenAICacheOK = true
	localOpenAICacheMu.Unlock()

	return publicModelPayload(specs)
}

// ResolveLocalOpenAIModel resolves a local-openai/<id> model cleanly against discovered specs or fallback.
func ResolveLocalOpenAIModel(modelID string) (ModelSpec, bool) {
	baseURL, _ := ConfiguredLocalOpenAI()
	if baseURL == "" || !strings.HasPrefix(modelID, "local-openai/") {
		return ModelSpec{}, false
	}
	localOpenAICacheMu.Lock()
	for _, spec := range localOpenAICached {
		if spec.ID == modelID {
			localOpenAICacheMu.Unlock()
			return spec, true
		}
	}
	localOpenAICacheMu.Unlock()

	rawName := strings.TrimPrefix(modelID, "local-openai/")
	if rawName == "" {
		return ModelSpec{}, false
	}
	return ModelSpec{
		ID:               modelID,
		Name:             rawName,
		Provider:         "Local OpenAI",
		Tier:             "Local",
		ContextTokens:    32768,
		MaxOutputTokens:  8192,
		SupportsTools:    true,
		SupportsVision:   looksLikeVisionModel(rawName),
		Discovered:       true,
		DefaultRunBudget: 0,
	}, true
}

func probeLocalOpenAIModels(baseURL, apiKey string) []ModelSpec {
	modelsURL := openAIEndpointPath(baseURL, "/models")
	ctx, cancel := context.WithTimeout(context.Background(), localOpenAIProbeLimit)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return nil
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	client := localHTTPClient(modelsURL, localOpenAIProbeLimit)
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}

	var envelope struct {
		Data []discoveredModel `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&envelope); err != nil {
		return nil
	}
	specs := make([]ModelSpec, 0, len(envelope.Data))
	for _, m := range envelope.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		ctxTokens := firstPositive(m.ContextWindow, m.InputTokenLimit, 32768)
		outTokens := firstPositive(m.MaxCompletionTokens, m.OutputTokenLimit, 8192)
		if ctxTokens < 4096 {
			ctxTokens = 32768
		}
		if outTokens < 1024 {
			outTokens = 8192
		}
		specs = append(specs, ModelSpec{
			ID:                "local-openai/" + id,
			Name:              id,
			Provider:          "Local OpenAI",
			Tier:              "Local",
			ContextTokens:     ctxTokens,
			MaxOutputTokens:   outTokens,
			SupportsTools:     true,
			SupportsVision:    looksLikeVisionModel(id),
			SupportsReasoning: looksLikeReasoningModel(id),
			Discovered:        true,
			DefaultRunBudget:  0,
		})
	}
	return specs
}

func looksLikeVisionModel(name string) bool {
	low := strings.ToLower(name)
	return containsAnyModelFragment(low, "vision", "-vl", "llava", "minicpm-v", "qwen2.5-vl", "qwen3-vl", "pixtral", "moondream", "gemma-3")
}

func looksLikeReasoningModel(name string) bool {
	low := strings.ToLower(name)
	return containsAnyModelFragment(low, "r1", "qwq", "thinking", "reason", "o1", "o3")
}
