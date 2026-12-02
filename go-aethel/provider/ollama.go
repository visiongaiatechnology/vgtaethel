// STATUS: DIAMANT VGT SUPREME
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Ollama probes must never block the model registry or health endpoints.
// Windows + "localhost" can stall on IPv6/half-open sockets; use a hard
// context deadline, 127.0.0.1 IPv4 loopback dialing, and a short TTL cache.

const (
	ollamaProbeTimeout     = 350 * time.Millisecond
	ollamaShowProbeTimeout = 300 * time.Millisecond
	ollamaCacheTTL         = 5 * time.Second
)

var (
	ollamaCacheMu     sync.Mutex
	ollamaCacheAt     time.Time
	ollamaCacheModels []map[string]interface{}
	ollamaSpecCache   = map[string]ModelSpec{}
	ollamaCacheOK     bool
)

// GetLocalOllamaModels queries the active Ollama instance (/api/tags + /api/show)
// with bounded timeouts and returns verified capability metadata.
func GetLocalOllamaModels() []map[string]interface{} {
	ollamaCacheMu.Lock()
	if ollamaCacheOK && time.Since(ollamaCacheAt) < ollamaCacheTTL {
		out := append([]map[string]interface{}(nil), ollamaCacheModels...)
		ollamaCacheMu.Unlock()
		return out
	}
	ollamaCacheMu.Unlock()

	models, specs := probeLocalOllamaModels()

	ollamaCacheMu.Lock()
	ollamaCacheModels = append([]map[string]interface{}(nil), models...)
	ollamaSpecCache = specs
	ollamaCacheAt = time.Now()
	ollamaCacheOK = true
	ollamaCacheMu.Unlock()

	return models
}

// LookupOllamaModelSpec returns the last probed ModelSpec for an ollama/<name> model.
func LookupOllamaModelSpec(modelID string) (ModelSpec, bool) {
	ollamaCacheMu.Lock()
	defer ollamaCacheMu.Unlock()
	spec, ok := ollamaSpecCache[modelID]
	return spec, ok
}

func probeLocalOllamaModels() ([]map[string]interface{}, map[string]ModelSpec) {
	baseURL := ConfiguredOllamaURL()
	tagsURL := baseURL + "/api/tags"
	ctx, cancel := context.WithTimeout(context.Background(), ollamaProbeTimeout)
	defer cancel()

	client := localHTTPClient(baseURL, ollamaProbeTimeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tagsURL, nil)
	if err != nil {
		return nil, map[string]ModelSpec{}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, map[string]ModelSpec{}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, map[string]ModelSpec{}
	}

	var result struct {
		Models []struct {
			Name    string `json:"name"`
			Details struct {
				Families []string `json:"families"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&result); err != nil {
		return nil, map[string]ModelSpec{}
	}

	list := make([]map[string]interface{}, 0, len(result.Models))
	specs := make(map[string]ModelSpec, len(result.Models))
	for _, m := range result.Models {
		if m.Name == "" {
			continue
		}
		capInfo := probeOllamaCapabilities(baseURL, m.Name, m.Details.Families)
		modelID := "ollama/" + m.Name
		spec := ModelSpec{
			ID:                modelID,
			Name:              m.Name,
			Provider:          "Ollama",
			Tier:              "Local",
			ContextTokens:     capInfo.contextTokens,
			MaxOutputTokens:   8192,
			SupportsTools:     capInfo.tools,
			SupportsVision:    capInfo.vision,
			SupportsReasoning: capInfo.thinking,
			Discovered:        true,
			DefaultRunBudget:  0,
		}
		specs[modelID] = spec
		list = append(list, map[string]interface{}{
			"id":                 spec.ID,
			"name":               spec.Name,
			"provider":           spec.Provider,
			"tier":               spec.Tier,
			"cost_input_1m":      0.0,
			"cost_output_1m":     0.0,
			"context_tokens":     spec.ContextTokens,
			"max_output_tokens":  spec.MaxOutputTokens,
			"supports_tools":     spec.SupportsTools,
			"supports_vision":    spec.SupportsVision,
			"supports_reasoning": spec.SupportsReasoning,
		})
	}
	return list, specs
}

type ollamaCapabilities struct {
	tools         bool
	vision        bool
	thinking      bool
	contextTokens int
}

func probeOllamaCapabilities(baseURL, modelName string, families []string) ollamaCapabilities {
	out := ollamaCapabilities{
		contextTokens: 32768,
		vision:        looksLikeVisionModel(modelName),
		thinking:      looksLikeReasoningModel(modelName),
	}
	for _, fam := range families {
		low := strings.ToLower(fam)
		if low == "clip" || low == "mllama" || strings.Contains(low, "vision") {
			out.vision = true
		}
	}

	body, err := json.Marshal(map[string]string{"model": modelName})
	if err != nil {
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), ollamaShowProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/show", bytes.NewReader(body))
	if err != nil {
		return out
	}
	req.Header.Set("Content-Type", "application/json")
	client := localHTTPClient(baseURL, ollamaShowProbeTimeout)
	resp, err := client.Do(req)
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out
	}

	var show struct {
		Template      string                 `json:"template"`
		Capabilities  []string               `json:"capabilities"`
		ProjectorInfo map[string]interface{} `json:"projector_info"`
		ModelInfo     map[string]interface{} `json:"model_info"`
		Details       struct {
			Families []string `json:"families"`
		} `json:"details"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&show); err != nil {
		return out
	}

	for _, c := range show.Capabilities {
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "tools":
			out.tools = true
		case "vision":
			out.vision = true
		case "thinking":
			out.thinking = true
		}
	}
	if !out.tools && (strings.Contains(show.Template, ".Tools") || strings.Contains(show.Template, "<tool_call>")) {
		out.tools = true
	}
	if len(show.ProjectorInfo) > 0 {
		out.vision = true
	}
	for _, fam := range show.Details.Families {
		low := strings.ToLower(fam)
		if low == "clip" || low == "mllama" || strings.Contains(low, "vision") {
			out.vision = true
		}
	}
	for k, v := range show.ModelInfo {
		if strings.HasSuffix(strings.ToLower(k), ".context_length") {
			if f, ok := v.(float64); ok && int(f) >= 2048 {
				out.contextTokens = int(f)
				break
			}
		}
	}
	return out
}
