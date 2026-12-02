package provider

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"go-aethel/security"
)

// SelectAvailable preserves the requested model when possible. If its provider
// is unavailable it selects the least-cost configured model with the same
// required modalities; tool/vision requirements are never silently weakened.
func (r *ProviderRegistry) SelectAvailable(modelID string, app KeyProvider, needsTools, needsVision bool) (ModelSpec, bool) {
	requested, ok := r.Resolve(modelID)
	if !ok {
		return ModelSpec{}, false
	}
	if providerConfigured(requested, app) && (!needsTools || requested.SupportsTools) && (!needsVision || requested.SupportsVision) {
		return requested, false
	}
	r.mu.RLock()
	candidates := make([]ModelSpec, 0, len(r.models))
	for _, spec := range r.models {
		if needsTools && !spec.SupportsTools || needsVision && !spec.SupportsVision || !providerConfigured(spec, app) {
			continue
		}
		candidates = append(candidates, spec)
	}
	r.mu.RUnlock()
	if len(candidates) == 0 {
		return requested, false
	}
	// Prioritize openai/gpt-oss-120b as the default fallback for DeepSeek models
	if strings.HasPrefix(modelID, "deepseek/") {
		for _, c := range candidates {
			if c.ID == "openai/gpt-oss-120b" {
				return c, true
			}
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		left := candidates[i].InputCostPerMTok + candidates[i].OutputCostPerMTok
		right := candidates[j].InputCostPerMTok + candidates[j].OutputCostPerMTok
		if left == right {
			return candidates[i].ID < candidates[j].ID
		}
		return left < right
	})
	return candidates[0], candidates[0].ID != modelID
}

// PreferredModel returns the least-cost model whose provider the operator has
// configured. It is the deterministic answer to "no model was requested": a
// background job, a scheduled task or a local analysis must never depend on a
// hardcoded vendor, and must never fail merely because the operator configured
// a different provider.
func (r *ProviderRegistry) PreferredModel(app KeyProvider, needsTools, needsVision bool) (ModelSpec, bool) {
	if r == nil || app == nil {
		return ModelSpec{}, false
	}
	r.mu.RLock()
	candidates := make([]ModelSpec, 0, len(r.models))
	for _, spec := range r.models {
		if spec.Provider == "Ollama" {
			continue
		}
		if needsTools && !spec.SupportsTools || needsVision && !spec.SupportsVision || !providerConfigured(spec, app) {
			continue
		}
		candidates = append(candidates, spec)
	}
	r.mu.RUnlock()
	if len(candidates) == 0 {
		return ModelSpec{}, false
	}
	sort.Slice(candidates, func(i, j int) bool {
		left := candidates[i].InputCostPerMTok + candidates[i].OutputCostPerMTok
		right := candidates[j].InputCostPerMTok + candidates[j].OutputCostPerMTok
		if left == right {
			return candidates[i].ID < candidates[j].ID
		}
		return left < right
	})
	return candidates[0], true
}

type providerProbe struct {
	name       string
	url        string
	key        string
	configured bool
	claude     bool
}

func ProbeProviderHealth(ctx context.Context, app KeyProvider) []ProviderHealth {
	localOpenAIURL, localOpenAIKey := ConfiguredLocalOpenAI()
	probes := []providerProbe{
		{name: "Groq", url: "https://api.groq.com/openai/v1/models", key: app.GetAPIKey(), configured: IsConfiguredProviderKey("Groq", app.GetAPIKey())},
		{name: "OpenAI", url: "https://api.openai.com/v1/models", key: app.GetOpenAIKey(), configured: IsConfiguredProviderKey("OpenAI", app.GetOpenAIKey())},
		{name: "DeepSeek", url: "https://api.deepseek.com/models", key: app.GetDeepSeekKey(), configured: IsConfiguredProviderKey("DeepSeek", app.GetDeepSeekKey())},
		{name: "Gemini", url: "https://generativelanguage.googleapis.com/v1beta/openai/models", key: app.GetGeminiKey(), configured: IsConfiguredProviderKey("Gemini", app.GetGeminiKey())},
		{name: "Claude", url: "https://api.anthropic.com/v1/models", key: app.GetClaudeKey(), configured: IsConfiguredProviderKey("Claude", app.GetClaudeKey()), claude: true},
		{name: "Ollama", url: ConfiguredOllamaURL() + "/api/tags", configured: true},
		{name: "Local OpenAI", url: LocalOpenAIModelsURL(), key: localOpenAIKey, configured: localOpenAIURL != ""},
	}
	results := make([]ProviderHealth, len(probes))
	var wg sync.WaitGroup
	for index, probe := range probes {
		index, probe := index, probe
		wg.Add(1)
		go func() {
			defer wg.Done()
			security.ProtectBackgroundTask("provider.health_probe."+probe.name, func() {
				if !probe.configured {
					results[index] = ProviderHealth{Provider: probe.name, Detail: "not configured"}
					return
				}
				probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
				defer cancel()
				req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, probe.url, nil)
				if err != nil {
					results[index] = ProviderHealth{Provider: probe.name, Configured: true, Detail: "probe creation failed"}
					return
				}
				if probe.key != "" {
					req.Header.Set("Authorization", "Bearer "+probe.key)
				}
				if probe.claude {
					req.Header.Del("Authorization")
					req.Header.Set("x-api-key", probe.key)
					req.Header.Set("anthropic-version", "2023-06-01")
				}
				resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
				if err != nil {
					results[index] = ProviderHealth{Provider: probe.name, Configured: true, Detail: "unreachable"}
					return
				}
				resp.Body.Close()
				detail := fmt.Sprintf("HTTP %d", resp.StatusCode)
				results[index] = ProviderHealth{Provider: probe.name, Configured: true, Reachable: resp.StatusCode < 500, Detail: detail}
			})
		}()
	}
	wg.Wait()
	return results
}

// openAILongContextThreshold is the point above which OpenAI doubles the input and
// cache rates for the ENTIRE request, not just the part above the line. A 300K-token
// request therefore costs noticeably more than a naive per-token calculation predicts,
// and the error grows with the context — which is exactly where Aethel operates.
//
// Only the input and cached rates are doubled. The output rate is not part of the
// surcharge, so doubling the whole total would over-report on exactly the long,
// output-heavy runs this product produces.
const openAILongContextThreshold = 272000

// CalculateInferenceCost returns the USD cost of one inference.
//
// The OpenAI long-context surcharge is applied here rather than in the cache layer
// because it multiplies the whole input side of the request, not the cached portion:
// a caller that asked only the cache helper would under-report by half on exactly the
// large contexts the surcharge exists for.
func CalculateInferenceCost(modelID string, inputTokens, outputTokens, cachedTokens int) float64 {
	registry := NewProviderRegistry()
	if spec, ok := registry.Resolve(modelID); ok {
		missTokens := inputTokens - cachedTokens
		if missTokens < 0 {
			missTokens = 0
		}
		inputCost := (float64(missTokens)*spec.InputCostPerMTok + float64(cachedTokens)*spec.CachedCostPerMTok) / 1000000.0
		outputCost := float64(outputTokens) * spec.OutputCostPerMTok / 1000000.0
		if spec.Provider == "OpenAI" && inputTokens > openAILongContextThreshold {
			inputCost *= 2
		}
		return inputCost + outputCost
	}
	inputPrice := 0.0
	outputPrice := 0.0
	cacheHitPrice := 0.0

	id := modelID
	if strings.HasPrefix(id, "deepseek/") {
		id = strings.TrimPrefix(id, "deepseek/")
	} else if strings.HasPrefix(id, "openai-native/") {
		id = strings.TrimPrefix(id, "openai-native/")
	} else if strings.HasPrefix(id, "gemini/") {
		id = strings.TrimPrefix(id, "gemini/")
	} else if strings.HasPrefix(id, "claude/") {
		id = strings.TrimPrefix(id, "claude/")
	}

	switch id {
	case "openai/gpt-oss-20b":
		inputPrice = 0.075
		outputPrice = 0.30
	case "openai/gpt-oss-120b":
		inputPrice = 0.15
		outputPrice = 0.60
	case "meta-llama/llama-4-scout-17b-16e-instruct":
		inputPrice = 0.11
		outputPrice = 0.34
	case "qwen/qwen3.8-27b":
		inputPrice = 0.80
		outputPrice = 4.00
	case "deepseek-flash":
		inputPrice = 0.30
		cacheHitPrice = 0.006
		outputPrice = 1.20
	case "gpt-6-astra":
		inputPrice = 10.00
		cacheHitPrice = 1.00
		outputPrice = 50.00
	case "gpt-6.1-sol":
		inputPrice = 2.00
		cacheHitPrice = 0.20
		outputPrice = 10.00
	case "gpt-6-luna":
		inputPrice = 0.10
		cacheHitPrice = 0.01
		outputPrice = 0.50
	case "gemini-3.8-flash":
		inputPrice = 0.75
		cacheHitPrice = 0.075
		outputPrice = 3.75
	case "claude-sonnet-5-5":
		inputPrice = 2.00
		cacheHitPrice = 0.20
		outputPrice = 10.00
	case "claude-opus-5-5":
		inputPrice = 4.00
		cacheHitPrice = 0.40
		outputPrice = 20.00
	case "claude-fable-5-1":
		inputPrice = 10.00
		cacheHitPrice = 1.00
		outputPrice = 50.00
	case "claude-haiku-4-5-20251001":
		inputPrice = 1.00
		cacheHitPrice = 0.10
		outputPrice = 5.00

	// ── Retired generations, kept for historical accounting ──────────────────
	// These are no longer selectable, but runs already persisted in
	// vgt_workspace/agent_runs.json still name them. Removing the prices would
	// silently report those runs as free, so the historical rates stay until the
	// last run that references them has aged out.
	case "qwen/qwen3.6-27b":
		inputPrice = 0.60
		outputPrice = 3.00
	case "deepseek-v4-flash":
		inputPrice = 0.14
		cacheHitPrice = 0.0028
		outputPrice = 0.28
	case "deepseek-v4-pro":
		inputPrice = 0.435
		cacheHitPrice = 0.003625
		outputPrice = 0.87
	case "gpt-5.6-sol":
		inputPrice = 5.00
		cacheHitPrice = 0.50
		outputPrice = 30.00
	case "gpt-5.6-terra":
		inputPrice = 2.50
		cacheHitPrice = 0.25
		outputPrice = 15.00
	case "gpt-5.6-luna":
		inputPrice = 1.00
		cacheHitPrice = 0.10
		outputPrice = 6.00
	case "gemini-3.5-flash":
		inputPrice = 1.50
		cacheHitPrice = 0.15
		outputPrice = 9.00
	case "gemini-3.1-flash-lite":
		inputPrice = 0.25
		cacheHitPrice = 0.025
		outputPrice = 1.50
	case "gemini-3.1-pro-preview":
		inputPrice = 2.00
		cacheHitPrice = 0.20
		outputPrice = 12.00
	case "claude-fable-5":
		inputPrice = 10.00
		cacheHitPrice = 1.00
		outputPrice = 50.00
	case "claude-opus-4-8":
		inputPrice = 5.00
		cacheHitPrice = 0.50
		outputPrice = 25.00
	case "claude-sonnet-4-6":
		inputPrice = 3.00
		cacheHitPrice = 0.30
		outputPrice = 15.00
	case "claude-haiku-4-5":
		inputPrice = 1.00
		cacheHitPrice = 0.10
		outputPrice = 5.00
	}

	missTokens := inputTokens - cachedTokens
	if missTokens < 0 {
		missTokens = 0
	}

	cost := (float64(missTokens) * inputPrice / 1000000.0) +
		(float64(cachedTokens) * cacheHitPrice / 1000000.0) +
		(float64(outputTokens) * outputPrice / 1000000.0)

	return cost
}
