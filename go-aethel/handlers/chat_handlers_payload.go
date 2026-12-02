package handlers

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"go-aethel/agent"
	"go-aethel/personal"
	"go-aethel/provider"
	"go-aethel/skills"
)

func buildChatMessages(req ChatRequest, isDeepSeek, isOllama bool, actualModelID string) (string, []map[string]interface{}, []map[string]interface{}) {
	rawMessages := []map[string]interface{}{}
	// A text-only structured request is machine-consumed and carries its own contract.
	programmaticCall := req.TextOnly && req.StructuredJSON
	systemPromptText := buildChatSystemPrompt(req.SystemPrompt, req.SphereActive, personal.BuildPersonalContext(state.personal), programmaticCall)

	rawMessages = append(rawMessages, map[string]interface{}{
		"role":    "system",
		"content": systemPromptText,
	})
	for _, m := range req.Messages {
		var mapped map[string]interface{}
		if err := json.Unmarshal(m, &mapped); err == nil {
			delete(mapped, "model_id")
			delete(mapped, "run_id")
			delete(mapped, "agent_run_id")
			delete(mapped, "session_id")
			delete(mapped, "timestamp")
			if !isDeepSeek {
				delete(mapped, "reasoning_content")
			}
			rawMessages = append(rawMessages, mapped)
		}
	}

	rawMessages = sanitizeMessagesForAPI(rawMessages)

	if shouldAttachViewportScreenshot(req, actualModelID, rawMessages) {
		lastUserIdx := -1
		for i := len(rawMessages) - 1; i >= 0; i-- {
			if rawMessages[i]["role"] == "user" {
				lastUserIdx = i
				break
			}
		}

		if lastUserIdx != -1 {
			imgBytes, err := skills.GetLatestScreenshot()
			if err == nil && len(imgBytes) > 0 {
				base64Img := base64.StdEncoding.EncodeToString(imgBytes)
				dataURI := "data:image/jpeg;base64," + base64Img

				origText := ""
				if contentStr, ok := rawMessages[lastUserIdx]["content"].(string); ok {
					origText = contentStr
				}

				rawMessages[lastUserIdx]["content"] = []map[string]interface{}{
					{
						"type": "text",
						"text": origText,
					},
					{
						"type": "image_url",
						"image_url": map[string]interface{}{
							"url": dataURI,
						},
					},
				}
				log.Printf("[LiveOperator] Attached desktop screenshot to last user prompt (%d base64 bytes)", len(base64Img))
			} else {
				log.Printf("[LiveOperator] Screenshot capture failed or returned empty: %v", err)
			}
		}
	}

	var compactSummary string
	if isDeepSeek {
		compactSummary, rawMessages = agent.CompactMessagesPreservingSystem(rawMessages)
	}

	var messages []map[string]interface{}

	if isDeepSeek {
		messages = append(messages, rawMessages[0])
		if compactSummary != "" {
			messages = append(messages, map[string]interface{}{
				"role":    "user",
				"content": tag("session_summary", compactSummary),
			})
		}
		messages = append(messages, rawMessages[1:]...)
	} else {
		messages = rawMessages
	}

	if isOllama && req.SystemPrompt != "" {
		firstUserIndex := -1
		for i, m := range messages {
			if m["role"] == "user" {
				firstUserIndex = i
				break
			}
		}
		if firstUserIndex != -1 {
			if origContent, ok := messages[firstUserIndex]["content"].(string); ok {
				if !strings.HasPrefix(origContent, "SYSTEM PROTOCOL:") {
					messages[firstUserIndex]["content"] = fmt.Sprintf("SYSTEM PROTOCOL:\n%s\n\nOPERATOR INPUT:\n%s", req.SystemPrompt, origContent)
				}
			}
		}
	}
	return systemPromptText, rawMessages, messages
}

func buildChatAPIRequest(w http.ResponseWriter, req ChatRequest, actualModelID, systemPromptText string, rawMessages, messages []map[string]interface{}, isDeepSeek, isGPTOSS, useClaudeAdapter, isOpenAINative, isGemini bool) (map[string]interface{}, []byte, bool, bool, bool) {
	payload := map[string]interface{}{
		"model":          actualModelID,
		"messages":       messages,
		"stream":         true,
		"stream_options": map[string]interface{}{"include_usage": true},
	}

	// The output ceiling is honoured on this path too. It was set only on the Claude
	// payload, so every other provider ran without one — and a reasoning request with no
	// ceiling can spend its entire budget on thinking and return empty content, which is
	// indistinguishable from a model that had nothing to say.
	if req.MaxTokens > 0 {
		payload["max_tokens"] = req.MaxTokens
	}

	applyReasoningOptions(payload, actualModelID, req)

	if isDeepSeek {
		applyDeepSeekReasoningOptions(payload, actualModelID, req)
	} else if !isGPTOSS {
		payload["temperature"] = req.Temperature
	}
	applyStructuredResponseOptions(payload, isDeepSeek, req)

	if req.UseTools {
		// Astra and Sol cannot carry tools on Chat Completions at all: tool calling
		// with reasoning requires the Responses API, and neither model can switch
		// thinking off to work around it. Sending anyway produces an opaque vendor
		// 400 that looks like a network failure, so the refusal is stated here while
		// nothing has been streamed yet.
		if constraint, known := provider.ToolCallingConstraintFor(actualModelID); known && constraint.NeedsResponsesAPI {
			http.Error(w, "Das Modell "+actualModelID+" kann Werkzeuge nicht über die Chat-Completions-Schnittstelle aufrufen; dafür ist die OpenAI Responses API nötig, die Aethel noch nicht anspricht. Wähle für Werkzeug-Aufgaben ein anderes Modell (z. B. GPT OSS 120B, DeepSeek Flash oder Claude).",
				http.StatusBadRequest)
			return nil, nil, false, false, true
		}
		tools := requestToolDefinitions(req)
		if len(tools) > 0 {
			payload["tools"] = agent.SortedToolDefinitions(tools)
			payload["tool_choice"] = "auto"
		}
	}

	jsonBytes, err := json.Marshal(payload)
	if err != nil {
		fmt.Fprintf(w, "data: [SYSTEM ERROR]: Marshalling failed.\n\n")
		return nil, nil, false, false, true
	}

	if useClaudeAdapter {
		var claudeSystem string
		var claudeMessages []map[string]interface{}
		for _, msg := range messages {
			role, _ := msg["role"].(string)
			if role == "system" {
				if c, ok := msg["content"].(string); ok {
					claudeSystem = c
				}
				continue
			}
			if role == "tool" {
				claudeMessages = append(claudeMessages, map[string]interface{}{
					"role": "user",
					"content": []map[string]interface{}{
						{
							"type":        "tool_result",
							"tool_use_id": msg["tool_call_id"],
							"content":     msg["content"],
						},
					},
				})
				continue
			}
			claudeMsg := map[string]interface{}{
				"role":    role,
				"content": msg["content"],
			}
			claudeMessages = append(claudeMessages, claudeMsg)
		}

		var claudeTools []map[string]interface{}
		if req.UseTools {
			for _, m := range requestToolDefinitions(req) {
				if fn, ok := m["function"].(map[string]interface{}); ok {
					params := fn["parameters"]
					claudeTools = append(claudeTools, map[string]interface{}{
						"name":         fn["name"],
						"description":  fn["description"],
						"input_schema": params,
					})
				}
			}
		}

		claudePayload := map[string]interface{}{
			"model":      actualModelID,
			"max_tokens": 16000,
			"messages":   claudeMessages,
			"stream":     true,
		}
		if claudeSystem != "" {
			// Claude is the one vendor whose prefix cache is opt-in: without a
			// cache_control breakpoint the provider caches nothing, so leaving this
			// out does not mean "use the default" — it means "pay full price".
			//
			// The breakpoint goes on the system block, which is the stable head built
			// by buildChatSystemPrompt: platform contract, caller identity, OS context.
			// Everything volatile (Sphere mode, personal context, the per-second
			// runtime block) sits after it, so the cached region ends exactly where the
			// stable region does.
			//
			// The 1h TTL is chosen for the run lengths Aethel actually produces — long
			// coding and research sessions — where a 5m entry would expire between
			// turns and be re-written at the 1.25x premium every time.
			if provider.SupportsCacheMode(actualModelID, provider.CacheExplicitBreakpoint) {
				claudePayload["system"] = []map[string]interface{}{{
					"type": "text",
					"text": claudeSystem,
					"cache_control": map[string]interface{}{
						"type": "ephemeral",
						"ttl":  "1h",
					},
				}}
			} else {
				claudePayload["system"] = claudeSystem
			}
		}
		if len(claudeTools) > 0 {
			claudePayload["tools"] = claudeTools
		}
		claudeReasoning := applyClaudeReasoningOptions(claudePayload, actualModelID, req)
		if req.Temperature > 0 && !claudeReasoning {
			claudePayload["temperature"] = req.Temperature
		}
		claudeBytes, err := json.Marshal(claudePayload)
		if err != nil {
			fmt.Fprintf(w, "data: [SYSTEM ERROR]: Claude payload marshalling failed.\n\n")
			return nil, nil, false, false, true
		}
		jsonBytes = claudeBytes
	}

	// ── Native transports ────────────────────────────────────────────────
	// Two vendors need their own API for combinations the OpenAI-compatible endpoints
	// cannot express. OpenAI needs /v1/responses for tool calling together with
	// reasoning, because Astra and Sol cannot switch thinking off. Gemini needs the
	// native API for thought signatures, which the compatibility layer has no field
	// for. Both decisions come from the capability matrix rather than from a name
	// comparison, so a model added later routes correctly on its own.
	useResponsesTransport := isOpenAINative && needsResponsesTransport(actualModelID, req.UseTools)
	useGeminiNative := isGemini && needsGeminiNativeTransport(actualModelID, req.UseTools)

	if useResponsesTransport || useGeminiNative {
		nativeTools := []map[string]interface{}{}
		if req.UseTools {
			nativeTools = requestToolDefinitions(req)
		}
		var nativeBytes []byte
		var buildErr error
		if useResponsesTransport {
			nativeBytes, buildErr = buildResponsesPayload(actualModelID, systemPromptText, rawMessages, nativeTools, req, true)
		} else {
			nativeBytes, buildErr = buildGeminiPayload(actualModelID, systemPromptText, rawMessages, nativeTools, req, defaultGeminiSignatures)
		}
		if buildErr != nil {
			fmt.Fprintf(w, "data: [SYSTEM ERROR]: Der native Anfrage-Payload konnte nicht erstellt werden.\n\n")
			return nil, nil, false, false, true
		}
		jsonBytes = nativeBytes
	}
	return payload, jsonBytes, useResponsesTransport, useGeminiNative, false
}
