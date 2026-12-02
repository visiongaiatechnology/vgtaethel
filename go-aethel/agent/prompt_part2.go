package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"go-aethel/security"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
)

// SortedToolDefinitions returns tool definitions with deterministic ordering
func SortedToolDefinitions(tools []map[string]interface{}) []map[string]interface{} {
	if len(tools) == 0 {
		return tools
	}

	// Sort by name
	sort.Slice(tools, func(i, j int) bool {
		nameI, _ := tools[i]["name"].(string)
		nameJ, _ := tools[j]["name"].(string)
		return nameI < nameJ
	})

	// For each tool, sort its JSON fields deterministically
	for i := range tools {
		if function, ok := tools[i]["function"].(map[string]interface{}); ok {
			if params, ok := function["parameters"].(map[string]interface{}); ok {
				if properties, ok := params["properties"].(map[string]interface{}); ok {
					// Create sorted property map
					sortedProps := make(map[string]interface{})
					keys := make([]string, 0, len(properties))
					for k := range properties {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						sortedProps[k] = properties[k]
					}
					params["properties"] = sortedProps
				}
				// Sort required array if present
				if required, ok := params["required"].([]interface{}); ok {
					sort.Slice(required, func(a, b int) bool {
						strA, _ := required[a].(string)
						strB, _ := required[b].(string)
						return strA < strB
					})
				}
			}
		}
	}

	return tools
}

// ────────────────────────────────────────────────────────────────────
// FILE CONTEXT WITH HASH REFERENCES
// ────────────────────────────────────────────────────────────────────

// FileRef represents a file with content hash for caching
type FileRef struct {
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Summary string `json:"summary"`
}

// MakeFileRef creates a file reference with hash
func MakeFileRef(path string, maxSummaryLen int) (*FileRef, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	h := sha256.Sum256(data)
	hash := hex.EncodeToString(h[:])

	content := string(data)
	if maxSummaryLen > 0 && len(content) > maxSummaryLen {
		content = content[:maxSummaryLen]
	}
	// Take first meaningful line as summary
	lines := strings.SplitN(content, "\n", 2)
	summary := strings.TrimSpace(lines[0])
	if len(summary) > 200 {
		summary = summary[:197] + "..."
	}

	return &FileRef{
		Path:    path,
		SHA256:  hash,
		Summary: summary,
	}, nil
}

// ────────────────────────────────────────────────────────────────────
// CACHE WARMUP
// ────────────────────────────────────────────────────────────────────

const deepseekAPIURL = "https://api.deepseek.com/chat/completions"

// WarmupDeepSeekCache sends a minimal request to prime the prefix cache
func WarmupDeepSeekCache(apiKey string) {
	cacheWarmupMu.Lock()
	if cacheWarmupDone {
		cacheWarmupMu.Unlock()
		return
	}
	cacheWarmupMu.Unlock()

	if apiKey == "" || !strings.HasPrefix(apiKey, "sk-") {
		log.Printf("[CACHE-WARMUP] Übersprungen — kein DeepSeek-Key")
		return
	}

	parts := PromptParts{}
	staticPrefix := BuildStaticPrefix(parts)

	payload := map[string]interface{}{
		"model":      "deepseek-flash",
		"messages":   []map[string]interface{}{{"role": "system", "content": staticPrefix}, {"role": "user", "content": "ACK only."}},
		"thinking":   map[string]interface{}{"type": "enabled"},
		"max_tokens": 1,
		"stream":     false,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		log.Printf("[CACHE-WARMUP] Marshal-Fehler: %v", err)
		return
	}

	go security.ProtectBackgroundTask("agent.deepseek_cache_warmup", func() {
		req, err := http.NewRequest("POST", deepseekAPIURL, bytes.NewBuffer(body))
		if err != nil {
			log.Printf("[CACHE-WARMUP] Request-Fehler: %v", err)
			return
		}
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			log.Printf("[CACHE-WARMUP] HTTP-Fehler: %v", err)
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode == 200 {
			var result struct {
				Usage DeepSeekUsage `json:"usage"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&result)
			log.Printf("[CACHE-WARMUP] Erfolgreich | Hit=%d Miss=%d | Ratio=%.1f%% (%s)",
				result.Usage.PromptCacheHitTokens,
				result.Usage.PromptCacheMissTokens,
				CacheHitRatio(result.Usage)*100,
				CacheAmpelFor(result.Usage),
			)
		} else {
			log.Printf("[CACHE-WARMUP] HTTP %d — übersprungen", resp.StatusCode)
		}

		cacheWarmupMu.Lock()
		cacheWarmupDone = true
		cacheWarmupMu.Unlock()
	})
}
