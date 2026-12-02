package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"go-aethel/security"
)

// ModelSpec is the authoritative model contract shared by UI, chat, cost
// tracking and agent runs. Unregistered models are never given tool access.

type KeyProvider interface {
	GetAPIKey() string
	GetOpenAIKey() string
	GetDeepSeekKey() string
	GetGeminiKey() string
	GetClaudeKey() string
}

type ModelSpec struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Provider          string   `json:"provider"`
	Tier              string   `json:"tier"`
	InputCostPerMTok  float64  `json:"cost_input_1m"`
	OutputCostPerMTok float64  `json:"cost_output_1m"`
	CachedCostPerMTok float64  `json:"cost_cached_input_1m,omitempty"`
	ContextTokens     int      `json:"context_tokens"`
	MaxOutputTokens   int      `json:"max_output_tokens"`
	SupportsTools     bool     `json:"supports_tools"`
	SupportsVision    bool     `json:"supports_vision"`
	SupportsReasoning bool     `json:"supports_reasoning"`
	ReasoningOptions  []string `json:"reasoning_options,omitempty"`
	DefaultReasoning  string   `json:"default_reasoning,omitempty"`
	Discovered        bool     `json:"discovered,omitempty"`
	DefaultRunBudget  float64  `json:"default_run_budget_usd"`
}

type ProviderHealth struct {
	Provider   string `json:"provider"`
	Configured bool   `json:"configured"`
	Reachable  bool   `json:"reachable"`
	Detail     string `json:"detail"`
}

type ProviderRegistry struct {
	mu               sync.RWMutex
	models           map[string]ModelSpec
	lastDiscovery    time.Time
	discoveryRunning bool
}

func NewProviderRegistry() *ProviderRegistry {
	r := &ProviderRegistry{models: make(map[string]ModelSpec)}
	for _, spec := range defaultModelSpecs() {
		r.models[spec.ID] = spec
	}
	return r
}

func defaultModelSpecs() []ModelSpec {
	// Pricing/capabilities are data, deliberately isolated from transport code.
	//
	// Updated to the current provider generations. The ID prefix decides the transport:
	// chat_handlers.go routes "deepseek/", "gemini/", "claude/", "openai-native/" and
	// "ollama/" to their vendor endpoints and sends everything else to Groq — so
	// "openai/gpt-oss-*" and "qwen/*" are Groq models, while "openai-native/*" are not.
	//
	// Cached-input pricing follows each vendor's published cache-read discount where the
	// vendor does not publish a standalone figure: Anthropic and OpenAI bill cache reads
	// at 10% of the input rate.
	return []ModelSpec{
		// ── DeepSeek ──────────────────────────────────────────────────────────
		{ID: "deepseek/deepseek-flash", Name: "DeepSeek Flash (V4.1)", Provider: "DeepSeek", Tier: "Diamond", InputCostPerMTok: .3, OutputCostPerMTok: 1.2, CachedCostPerMTok: .006, ContextTokens: 1000000, MaxOutputTokens: 32000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"none", "low", "high", "max"}, DefaultReasoning: "high", DefaultRunBudget: 2},
		{ID: "deepseek/deepseek-v4-pro", Name: "DeepSeek V4 Pro", Provider: "DeepSeek", Tier: "Diamond", InputCostPerMTok: 1.32, OutputCostPerMTok: 3.96, CachedCostPerMTok: .044, ContextTokens: 1000000, MaxOutputTokens: 65536, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"none", "low", "high", "max"}, DefaultReasoning: "high", DefaultRunBudget: 4},
		// ── Groq ──────────────────────────────────────────────────────────────
		{ID: "qwen/qwen3.8-27b", Name: "Qwen 3.8 27B", Provider: "Groq", Tier: "Platinum", InputCostPerMTok: .80, OutputCostPerMTok: 4.00, ContextTokens: 131072, MaxOutputTokens: 16384, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"none", "default", "low", "medium", "high"}, DefaultReasoning: "none", DefaultRunBudget: 2},
		{ID: "openai/gpt-oss-120b", Name: "GPT OSS 120B (Logic Core)", Provider: "Groq", Tier: "Platinum", InputCostPerMTok: .15, OutputCostPerMTok: .60, ContextTokens: 131072, MaxOutputTokens: 65536, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high"}, DefaultReasoning: "medium", DefaultRunBudget: 2},
		{ID: "openai/gpt-oss-20b", Name: "GPT OSS 20B (Safety Core)", Provider: "Groq", Tier: "Gold", InputCostPerMTok: .075, OutputCostPerMTok: .30, ContextTokens: 131072, MaxOutputTokens: 65536, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high"}, DefaultReasoning: "medium", DefaultRunBudget: 1},
		{ID: "llama-3.3-70b-versatile", Name: "Llama 3.3 70B Versatile (Groq)", Provider: "Groq", Tier: "Gold", InputCostPerMTok: .59, OutputCostPerMTok: .79, ContextTokens: 131072, MaxOutputTokens: 32768, SupportsTools: true, SupportsVision: false, SupportsReasoning: false, ReasoningOptions: nil, DefaultReasoning: "none", DefaultRunBudget: 2},
		{ID: "llama-3.1-8b-instant", Name: "Llama 3.1 8B Instant (Groq)", Provider: "Groq", Tier: "Silver", InputCostPerMTok: .05, OutputCostPerMTok: .08, ContextTokens: 131072, MaxOutputTokens: 131072, SupportsTools: true, SupportsVision: false, SupportsReasoning: false, ReasoningOptions: nil, DefaultReasoning: "none", DefaultRunBudget: 1},
		// ── OpenAI ────────────────────────────────────────────────────────────
		{ID: "openai-native/gpt-6.2-astra", Name: "GPT-6.2 Astra", Provider: "OpenAI", Tier: "Diamond", InputCostPerMTok: 8, OutputCostPerMTok: 40, CachedCostPerMTok: .40, ContextTokens: 1050000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high", "xhigh", "max"}, DefaultReasoning: "", DefaultRunBudget: 12},
		{ID: "openai-native/gpt-6.2-sol", Name: "GPT-6.2 Sol", Provider: "OpenAI", Tier: "Diamond", InputCostPerMTok: 2, OutputCostPerMTok: 10, CachedCostPerMTok: .10, ContextTokens: 1050000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high", "xhigh", "max"}, DefaultReasoning: "medium", DefaultRunBudget: 5},
		{ID: "openai-native/gpt-6.1-terra", Name: "GPT-6.1 Terra", Provider: "OpenAI", Tier: "Diamond", InputCostPerMTok: 1, OutputCostPerMTok: 5, CachedCostPerMTok: .05, ContextTokens: 1050000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"none", "low", "medium", "high", "xhigh", "max"}, DefaultReasoning: "medium", DefaultRunBudget: 3},
		{ID: "openai-native/gpt-6-astra", Name: "GPT-6 Astra", Provider: "OpenAI", Tier: "Diamond", InputCostPerMTok: 10, OutputCostPerMTok: 50, CachedCostPerMTok: 1, ContextTokens: 1050000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high", "xhigh", "max"}, DefaultReasoning: "", DefaultRunBudget: 12},
		{ID: "openai-native/gpt-6.1-sol", Name: "GPT-6.1 Sol", Provider: "OpenAI", Tier: "Diamond", InputCostPerMTok: 2, OutputCostPerMTok: 10, CachedCostPerMTok: .10, ContextTokens: 1050000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high", "xhigh", "max"}, DefaultReasoning: "medium", DefaultRunBudget: 5},
		{ID: "openai-native/gpt-6-luna", Name: "GPT-6 Luna", Provider: "OpenAI", Tier: "Platinum", InputCostPerMTok: .1, OutputCostPerMTok: .5, CachedCostPerMTok: .01, ContextTokens: 1050000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"none", "low", "medium", "high", "xhigh", "max"}, DefaultReasoning: "medium", DefaultRunBudget: 2},
		// ── Gemini ────────────────────────────────────────────────────────────
		// Promotional input/output rates run through 2026-12-31 and double on 2027-01-01.
		// The registry carries the current rate; the renewal is recorded here so the next
		// person to touch this table knows the figure has an expiry.
		{ID: "gemini/gemini-4-argon", Name: "Gemini 4 Argon", Provider: "Gemini", Tier: "Diamond", InputCostPerMTok: 4, OutputCostPerMTok: 20, CachedCostPerMTok: .20, ContextTokens: 1048576, MaxOutputTokens: 65536, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high", "xhigh"}, DefaultReasoning: "medium", DefaultRunBudget: 8},
		{ID: "gemini/gemini-4-carbon", Name: "Gemini 4 Carbon", Provider: "Gemini", Tier: "Diamond", InputCostPerMTok: 4, OutputCostPerMTok: 20, CachedCostPerMTok: .20, ContextTokens: 1048576, MaxOutputTokens: 65536, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high"}, DefaultReasoning: "high", DefaultRunBudget: 8},
		{ID: "gemini/gemini-4-neon", Name: "Gemini 4 Neon", Provider: "Gemini", Tier: "Diamond", InputCostPerMTok: 3, OutputCostPerMTok: 15, CachedCostPerMTok: .15, ContextTokens: 1048576, MaxOutputTokens: 65536, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high", "xhigh"}, DefaultReasoning: "high", DefaultRunBudget: 6},
		{ID: "gemini/gemini-4-hydrogen", Name: "Gemini 4 Hydrogen", Provider: "Gemini", Tier: "Platinum", InputCostPerMTok: 1.5, OutputCostPerMTok: 7.5, CachedCostPerMTok: .075, ContextTokens: 1048576, MaxOutputTokens: 65536, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high"}, DefaultReasoning: "medium", DefaultRunBudget: 3},
		{ID: "gemini/gemini-3.8-flash", Name: "Gemini 3.8 Flash", Provider: "Gemini", Tier: "Diamond", InputCostPerMTok: .75, OutputCostPerMTok: 3.75, CachedCostPerMTok: .075, ContextTokens: 1048576, MaxOutputTokens: 65536, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high"}, DefaultReasoning: "medium", DefaultRunBudget: 3},
		// ── Claude ────────────────────────────────────────────────────────────
		{ID: "claude/claude-fable-5-2", Name: "Claude Fable 5.2", Provider: "Claude", Tier: "Diamond", InputCostPerMTok: 8, OutputCostPerMTok: 40, CachedCostPerMTok: .20, ContextTokens: 1000000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high", "xhigh", "max"}, DefaultReasoning: "high", DefaultRunBudget: 12},
		{ID: "claude/claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Provider: "Claude", Tier: "Diamond", InputCostPerMTok: 2, OutputCostPerMTok: 10, CachedCostPerMTok: .2, ContextTokens: 1000000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high", "xhigh", "max"}, DefaultReasoning: "high", DefaultRunBudget: 5},
		{ID: "claude/claude-opus-5-5", Name: "Claude Opus 5.5", Provider: "Claude", Tier: "Diamond", InputCostPerMTok: 4, OutputCostPerMTok: 20, CachedCostPerMTok: .20, ContextTokens: 1000000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high", "xhigh", "max"}, DefaultReasoning: "medium", DefaultRunBudget: 8},
		{ID: "claude/claude-fable-5-1", Name: "Claude Fable 5.1", Provider: "Claude", Tier: "Diamond", InputCostPerMTok: 10, OutputCostPerMTok: 50, CachedCostPerMTok: .25, ContextTokens: 1000000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high", "xhigh", "max"}, DefaultReasoning: "high", DefaultRunBudget: 12},
		{ID: "claude/claude-haiku-5-5", Name: "Claude Haiku 5.5", Provider: "Claude", Tier: "Platinum", InputCostPerMTok: .10, OutputCostPerMTok: .50, CachedCostPerMTok: .01, ContextTokens: 1000000, MaxOutputTokens: 128000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: []string{"low", "medium", "high"}, DefaultReasoning: "medium", DefaultRunBudget: 2},
		{ID: "claude/claude-haiku-4-5-20251001", Name: "Claude Haiku 4.5", Provider: "Claude", Tier: "Gold", InputCostPerMTok: 1, OutputCostPerMTok: 5, CachedCostPerMTok: .1, ContextTokens: 200000, MaxOutputTokens: 64000, SupportsTools: true, SupportsVision: true, SupportsReasoning: true, ReasoningOptions: nil, DefaultReasoning: "none", DefaultRunBudget: 2},
	}
}

func (r *ProviderRegistry) Resolve(modelID string) (ModelSpec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if spec, ok := r.models[modelID]; ok {
		return spec, true
	}
	if strings.HasPrefix(modelID, "ollama/") && modelID != "ollama/local-fallback" {
		if probed, ok := LookupOllamaModelSpec(modelID); ok {
			return probed, true
		}
		return ModelSpec{ID: modelID, Name: strings.TrimPrefix(modelID, "ollama/"), Provider: "Ollama", Tier: "Local", ContextTokens: 32768, MaxOutputTokens: 8192, DefaultRunBudget: 0}, true
	}
	if strings.HasPrefix(modelID, "local-openai/") {
		return ResolveLocalOpenAIModel(modelID)
	}
	return ModelSpec{}, false
}

func (r *ProviderRegistry) PublicModels() []map[string]interface{} {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return publicModelPayload(r.sortedModelsLocked())
}

// AvailableModels returns only providers the operator explicitly configured.
// Local Ollama models are appended by the HTTP layer after a live local probe.
func (r *ProviderRegistry) AvailableModels(app KeyProvider) []map[string]interface{} {
	if r == nil || app == nil {
		return []map[string]interface{}{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := r.sortedModelsLocked()
	available := make([]ModelSpec, 0, len(items))
	for _, spec := range items {
		if spec.Provider != "Ollama" && providerConfigured(spec, app) {
			available = append(available, spec)
		}
	}
	return publicModelPayload(available)
}

func (r *ProviderRegistry) sortedModelsLocked() []ModelSpec {
	items := make([]ModelSpec, 0, len(r.models))
	for _, spec := range r.models {
		items = append(items, spec)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items
}

func publicModelPayload(items []ModelSpec) []map[string]interface{} {
	models := make([]map[string]interface{}, 0, len(items))
	for _, spec := range items {
		models = append(models, map[string]interface{}{"id": spec.ID, "name": spec.Name, "provider": spec.Provider, "tier": spec.Tier, "cost_input_1m": spec.InputCostPerMTok, "cost_output_1m": spec.OutputCostPerMTok, "context_tokens": spec.ContextTokens, "max_output_tokens": spec.MaxOutputTokens, "supports_tools": spec.SupportsTools, "supports_vision": spec.SupportsVision, "supports_reasoning": spec.SupportsReasoning, "reasoning_options": append([]string(nil), spec.ReasoningOptions...), "default_reasoning": spec.DefaultReasoning, "discovered": spec.Discovered, "default_run_budget_usd": spec.DefaultRunBudget})
	}
	return models
}

type discoveredModel struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	DisplayName         string   `json:"displayName"`
	ContextWindow       int      `json:"context_window"`
	MaxCompletionTokens int      `json:"max_completion_tokens"`
	InputTokenLimit     int      `json:"inputTokenLimit"`
	OutputTokenLimit    int      `json:"outputTokenLimit"`
	SupportedMethods    []string `json:"supportedGenerationMethods"`
}

type modelListEnvelope struct {
	Data   []discoveredModel `json:"data"`
	Models []discoveredModel `json:"models"`
}

type discoveryTarget struct {
	provider       string
	url            string
	key            string
	prefix         string
	defaultContext int
	defaultOutput  int
	gemini         bool
	claude         bool
}

// RefreshAvailableModels augments the verified registry with live provider
// catalogs. Unknown live models are deliberately chat-only until their tool
// contract and pricing are verified; discovery can therefore never expand
// execution privileges implicitly.
func (r *ProviderRegistry) RefreshAvailableModels(ctx context.Context, app KeyProvider) {
	if r == nil || app == nil {
		return
	}
	r.mu.Lock()
	fresh := !r.lastDiscovery.IsZero() && time.Since(r.lastDiscovery) < 10*time.Minute
	if fresh || r.discoveryRunning {
		r.mu.Unlock()
		return
	}
	r.discoveryRunning = true
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.discoveryRunning = false
		r.mu.Unlock()
	}()

	targets := []discoveryTarget{
		{provider: "Groq", url: "https://api.groq.com/openai/v1/models", key: app.GetAPIKey(), defaultContext: 131072, defaultOutput: 16384},
		{provider: "OpenAI", url: "https://api.openai.com/v1/models", key: app.GetOpenAIKey(), prefix: "openai-native/", defaultContext: 128000, defaultOutput: 16384},
		{provider: "DeepSeek", url: "https://api.deepseek.com/models", key: app.GetDeepSeekKey(), prefix: "deepseek/", defaultContext: 128000, defaultOutput: 8192},
		{provider: "Gemini", url: "https://generativelanguage.googleapis.com/v1beta/models", key: app.GetGeminiKey(), prefix: "gemini/", defaultContext: 1000000, defaultOutput: 32768, gemini: true},
		{provider: "Claude", url: "https://api.anthropic.com/v1/models?limit=100", key: app.GetClaudeKey(), prefix: "claude/", defaultContext: 200000, defaultOutput: 16384, claude: true},
	}

	results := make(chan []ModelSpec, len(targets))
	var wg sync.WaitGroup
	attempted := 0
	for _, target := range targets {
		if !validDiscoveryKey(target.provider, target.key) {
			continue
		}
		attempted++
		wg.Add(1)
		go func(target discoveryTarget) {
			defer wg.Done()
			var discovered []ModelSpec
			if fault := security.CaptureBackgroundFault("provider.discovery."+target.provider, func() {
				discovered = discoverProviderModels(ctx, target)
			}); fault != nil {
				return
			}
			results <- discovered
		}(target)
	}
	if attempted == 0 {
		return
	}
	wg.Wait()
	close(results)

	r.mu.Lock()
	defer r.mu.Unlock()
	for specs := range results {
		for _, spec := range specs {
			if _, verified := r.models[spec.ID]; !verified {
				r.models[spec.ID] = spec
			}
		}
	}
	r.lastDiscovery = time.Now()
}

func validDiscoveryKey(providerName, key string) bool {
	return IsConfiguredProviderKey(providerName, key)
}

// IsConfiguredProviderKey is the single provider credential-format gate used
// by setup, health, model visibility and discovery. Keeping this decision in
// one place prevents an encrypted or malformed value from looking "ready" in
// one UI surface while being rejected by another.
func IsConfiguredProviderKey(providerName, key string) bool {
	key = strings.TrimSpace(key)
	switch providerName {
	case "Groq":
		return strings.HasPrefix(key, "gsk_")
	case "OpenAI", "DeepSeek":
		return strings.HasPrefix(key, "sk-")
	case "Gemini":
		return strings.HasPrefix(key, "AIza")
	case "Claude":
		return strings.HasPrefix(key, "sk-ant-")
	default:
		return false
	}
}

func HasConfiguredProvider(app KeyProvider) bool {
	if app == nil {
		return false
	}
	return IsConfiguredProviderKey("Groq", app.GetAPIKey()) ||
		IsConfiguredProviderKey("OpenAI", app.GetOpenAIKey()) ||
		IsConfiguredProviderKey("DeepSeek", app.GetDeepSeekKey()) ||
		IsConfiguredProviderKey("Gemini", app.GetGeminiKey()) ||
		IsConfiguredProviderKey("Claude", app.GetClaudeKey())
}

func discoverProviderModels(ctx context.Context, target discoveryTarget) []ModelSpec {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.url, nil)
	if err != nil {
		return nil
	}
	if target.gemini {
		req.Header.Set("x-goog-api-key", target.key)
	} else if target.claude {
		req.Header.Set("x-api-key", target.key)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+target.key)
	}
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil
	}
	var envelope modelListEnvelope
	decoder := json.NewDecoder(io.LimitReader(response.Body, 4<<20))
	if err := decoder.Decode(&envelope); err != nil {
		return nil
	}
	items := envelope.Data
	if len(items) == 0 {
		items = envelope.Models
	}
	models := make([]ModelSpec, 0, len(items))
	for _, item := range items {
		rawID := strings.TrimSpace(strings.TrimPrefix(item.ID, "models/"))
		if rawID == "" {
			rawID = strings.TrimSpace(strings.TrimPrefix(item.Name, "models/"))
		}
		if !isChatModelID(target.provider, rawID, item.SupportedMethods) {
			continue
		}
		contextTokens := firstPositive(item.ContextWindow, item.InputTokenLimit, target.defaultContext)
		outputTokens := firstPositive(item.MaxCompletionTokens, item.OutputTokenLimit, target.defaultOutput)
		name := strings.TrimSpace(item.DisplayName)
		if name == "" {
			name = rawID
		}
		reasoningOptions, defaultReasoning := discoveredReasoningContract(target.provider, rawID)
		models = append(models, ModelSpec{
			ID: target.prefix + rawID, Name: name, Provider: target.provider,
			Tier: "Live", ContextTokens: contextTokens, MaxOutputTokens: outputTokens,
			SupportsTools: false, SupportsVision: false, SupportsReasoning: len(reasoningOptions) > 0,
			ReasoningOptions: reasoningOptions, DefaultReasoning: defaultReasoning, Discovered: true, DefaultRunBudget: 1,
		})
	}
	return models
}

func discoveredReasoningContract(providerName, modelID string) ([]string, string) {
	id := strings.ToLower(modelID)
	if providerName == "Groq" && id == "qwen/qwen3-32b" {
		return []string{"none", "default"}, "default"
	}
	return nil, ""
}

func isChatModelID(providerName, id string, methods []string) bool {
	lower := strings.ToLower(id)
	if lower == "" || containsAnyModelFragment(lower, "embed", "moderation", "whisper", "tts", "audio", "image", "dall-e", "realtime", "transcrib", "prompt-guard", "safeguard", "compound") {
		return false
	}
	if providerName == "Gemini" {
		for _, method := range methods {
			if method == "generateContent" {
				return strings.Contains(lower, "gemini")
			}
		}
		return false
	}
	switch providerName {
	case "OpenAI":
		return strings.HasPrefix(lower, "gpt-") || strings.HasPrefix(lower, "o1") || strings.HasPrefix(lower, "o3") || strings.HasPrefix(lower, "o4")
	case "Claude":
		return strings.HasPrefix(lower, "claude-")
	default:
		return true
	}
}

func containsAnyModelFragment(value string, fragments ...string) bool {
	for _, fragment := range fragments {
		if strings.Contains(value, fragment) {
			return true
		}
	}
	return false
}

func firstPositive(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 1
}

func estimateChatTokens(systemPrompt string, rawMessages []json.RawMessage) int {
	bytes := len(systemPrompt)
	for _, raw := range rawMessages {
		bytes += len(raw)
	}
	return bytes/3 + 128 // conservative multilingual heuristic
}

func (r *ProviderRegistry) ValidateChat(modelID, systemPrompt string, messages []json.RawMessage, useTools, requiresVision bool) (ModelSpec, bool, error) {
	spec, ok := r.Resolve(modelID)
	if !ok {
		return ModelSpec{}, false, fmt.Errorf("model is not registered")
	}
	if estimateChatTokens(systemPrompt, messages) > spec.ContextTokens-spec.MaxOutputTokens {
		return ModelSpec{}, false, fmt.Errorf("conversation exceeds the safe context budget for this model")
	}
	if requiresVision && !spec.SupportsVision {
		return ModelSpec{}, false, fmt.Errorf("selected model does not support visual context")
	}
	return spec, useTools && spec.SupportsTools, nil
}

func providerConfigured(spec ModelSpec, app KeyProvider) bool {
	if app == nil {
		return false
	}
	switch spec.Provider {
	case "Groq":
		return IsConfiguredProviderKey("Groq", app.GetAPIKey())
	case "OpenAI":
		return IsConfiguredProviderKey("OpenAI", app.GetOpenAIKey())
	case "DeepSeek":
		return IsConfiguredProviderKey("DeepSeek", app.GetDeepSeekKey())
	case "Gemini":
		return IsConfiguredProviderKey("Gemini", app.GetGeminiKey())
	case "Claude":
		return IsConfiguredProviderKey("Claude", app.GetClaudeKey())
	case "Ollama":
		return len(GetLocalOllamaModels()) > 0
	case "Local OpenAI":
		base, _ := ConfiguredLocalOpenAI()
		return base != ""
	default:
		return false
	}
}
