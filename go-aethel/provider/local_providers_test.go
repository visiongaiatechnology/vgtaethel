// STATUS: DIAMANT VGT SUPREME
package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOllamaCapabilityProbingViaTagsAndShow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"models": []map[string]interface{}{
					{"name": "qwen3:8b", "details": map[string]interface{}{"families": []string{"qwen3"}}},
					{"name": "llama3.2-vision:11b", "details": map[string]interface{}{"families": []string{"mllama", "clip"}}},
				},
			})
		case "/api/show":
			var req struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Model == "qwen3:8b" {
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"capabilities": []string{"completion", "tools", "thinking"},
					"model_info":   map[string]interface{}{"qwen3.context_length": 65536},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"capabilities": []string{"completion", "vision"},
				"model_info":   map[string]interface{}{"mllama.context_length": 131072},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Cleanup(func() { ConfigureLocalEndpoints("", "", "") })
	ConfigureLocalEndpoints(srv.URL, "", "")

	models := GetLocalOllamaModels()
	if len(models) != 2 {
		t.Fatalf("expected 2 ollama models, got %d", len(models))
	}
	specQwen, ok := LookupOllamaModelSpec("ollama/qwen3:8b")
	if !ok || !specQwen.SupportsTools || !specQwen.SupportsReasoning || specQwen.ContextTokens != 65536 {
		t.Fatalf("unexpected qwen3 probed spec: ok=%v spec=%+v", ok, specQwen)
	}
	specVision, ok := LookupOllamaModelSpec("ollama/llama3.2-vision:11b")
	if !ok || !specVision.SupportsVision || specVision.SupportsTools {
		t.Fatalf("unexpected vision probed spec: ok=%v spec=%+v", ok, specVision)
	}
}

func TestLocalOpenAIDiscoveryAndAuthHeader(t *testing.T) {
	var seenAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []map[string]interface{}{
				{"id": "qwen2.5-coder-32b", "context_window": 32768},
			},
		})
	}))
	defer srv.Close()

	t.Cleanup(func() { ConfigureLocalEndpoints("", "", "") })
	ConfigureLocalEndpoints("", srv.URL, "local-secret")

	models := GetLocalOpenAIModels()
	if len(models) != 1 || models[0]["id"] != "local-openai/qwen2.5-coder-32b" {
		t.Fatalf("unexpected local-openai discovery: %+v", models)
	}
	if seenAuth != "Bearer local-secret" {
		t.Fatalf("expected Bearer auth header, got %q", seenAuth)
	}
	if got := LocalOpenAIChatCompletionsURL(); got != srv.URL+"/v1/chat/completions" {
		t.Fatalf("unexpected chat completions URL: %q", got)
	}
}
