package handlers

import (
	"encoding/json"
	"fmt"
	"strings"

	"go-aethel/agent"
)

type ChatRequest struct {
	ModelID             string            `json:"model_id"`
	Messages            []json.RawMessage `json:"messages"`
	Temperature         float64           `json:"temperature"`
	UseTools            bool              `json:"use_tools"`
	SystemPrompt        string            `json:"system_prompt"`
	ReasoningEffort     string            `json:"reasoning_effort,omitempty"`
	ReasoningVisibility string            `json:"reasoning_visibility,omitempty"`
	// ThinkingMode selects between_tools where the model supports it: up-front
	// thinking is suppressed and thinking happens only between tool calls.
	ThinkingMode string `json:"thinking_mode,omitempty"`
	// ThinkingBudgetTokens is the extended-thinking budget for models with no effort
	// ladder (Claude Haiku 4.5). Models that have a ladder ignore it.
	ThinkingBudgetTokens int `json:"thinking_budget_tokens,omitempty"`
	// MaxTokens bounds that budget: the vendor requires it strictly below max_tokens.
	MaxTokens int `json:"max_tokens,omitempty"`
	// ReasoningMode selects the separate OpenAI reasoning axis. "pro" is not a depth:
	// it is an independent mode that must never be folded into the effort level.
	ReasoningMode      string    `json:"reasoning_mode,omitempty"`
	LiveOperatorActive bool      `json:"live_operator_active"`
	SphereActive       bool      `json:"sphere_active"`
	TextOnly           bool      `json:"text_only,omitempty"`
	StructuredJSON     bool      `json:"structured_json,omitempty"`
	ToolAllowlist      *[]string `json:"tool_allowlist,omitempty"`
}

func applyStructuredResponseOptions(payload map[string]interface{}, isDeepSeek bool, request ChatRequest) {
	if isDeepSeek && request.StructuredJSON {
		payload["response_format"] = map[string]string{"type": "json_object"}
	}
}
func toolDefinitionsForRequest(liveOperator, sphereActive bool, requestedAllowlists ...[]string) []map[string]interface{} {
	// The Sphere workspace boundary is the Sphere profile baseline. Deriving it
	// from the capability catalog keeps the transport layer from silently
	// dropping authority that the profile was explicitly granted.
	sphereAllowed := map[string]bool{}
	for _, name := range agent.ProfileToolBaseline("sphere_workspace") {
		sphereAllowed[name] = true
	}
	toolsRaw := state.skills.ToToolDefinitions()
	tools := make([]map[string]interface{}, 0, len(toolsRaw))
	allowlist := map[string]bool{}
	filterRequested := len(requestedAllowlists) > 0
	if len(requestedAllowlists) > 0 {
		for _, name := range requestedAllowlists[0] {
			if name = strings.TrimSpace(name); name != "" {
				allowlist[name] = true
			}
		}
	}
	for _, raw := range toolsRaw {
		tool, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		function, ok := tool["function"].(map[string]interface{})
		name, _ := function["name"].(string)
		if filterRequested && !allowlist[name] {
			continue
		}
		if sphereActive && !sphereAllowed[name] {
			continue
		}
		if !liveOperator && (name == "gui_control" || name == "gui_window_control" || name == "vision_context") {
			continue
		}
		tools = append(tools, tool)
	}
	return tools
}

func requestToolDefinitions(request ChatRequest) []map[string]interface{} {
	if request.ToolAllowlist == nil {
		return toolDefinitionsForRequest(request.LiveOperatorActive, request.SphereActive)
	}
	return toolDefinitionsForRequest(request.LiveOperatorActive, request.SphereActive, *request.ToolAllowlist)
}

type ClaudeDelta struct {
	Type        string `json:"type"`
	Text        string `json:"text,omitempty"`
	Thinking    string `json:"thinking,omitempty"`
	PartialJSON string `json:"partial_json,omitempty"`
}

type ClaudeContentBlock struct {
	Type string `json:"type"`
	Name string `json:"name,omitempty"`
	ID   string `json:"id,omitempty"`
}

type ClaudeChunk struct {
	Type         string              `json:"type"`
	Index        int                 `json:"index"`
	Delta        *ClaudeDelta        `json:"delta,omitempty"`
	ContentBlock *ClaudeContentBlock `json:"content_block,omitempty"`
	Usage        *struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage,omitempty"`
	Message *struct {
		Usage *struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage,omitempty"`
	} `json:"message,omitempty"`
}

type ClaudeToolCallState struct {
	Index     int
	ID        string
	Name      string
	Arguments strings.Builder
}

func isVisionModel(modelID string) bool {
	id := strings.ToLower(modelID)
	return strings.Contains(id, "scout") ||
		strings.Contains(id, "llama-4") ||
		strings.Contains(id, "qwen3.6") ||
		strings.Contains(id, "deepseek") ||
		strings.Contains(id, "vision") ||
		strings.Contains(id, "gpt-5") ||
		strings.Contains(id, "gemini-3") ||
		strings.Contains(id, "claude-sonnet") ||
		strings.Contains(id, "claude-opus") ||
		strings.Contains(id, "claude-fable")
}

func messageTextForVisionTrigger(content interface{}) string {
	switch v := content.(type) {
	case string:
		return v
	case []interface{}:
		var parts []string
		for _, item := range v {
			if m, ok := item.(map[string]interface{}); ok {
				if text, ok := m["text"].(string); ok {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, " ")
	default:
		return ""
	}
}

func shouldAttachViewportScreenshot(req ChatRequest, modelID string, messages []map[string]interface{}) bool {
	if req.TextOnly {
		return false
	}
	if !isVisionModel(modelID) {
		return false
	}
	if req.LiveOperatorActive {
		return true
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i]["role"] != "user" {
			continue
		}
		text := strings.ToLower(messageTextForVisionTrigger(messages[i]["content"]))
		triggers := []string{
			"was siehst", "bildschirm", "screen", "screenshot", "sichtbar", "anzeige",
			"auf dem pc", "auf meinem pc", "auf youtube", "youtube", "video", "browser",
			"schau mal", "guck mal", "kannst du sehen",
		}
		for _, trigger := range triggers {
			if strings.Contains(text, trigger) {
				return true
			}
		}
		return false
	}
	return false
}

func sanitizeMessagesForAPI(messages []map[string]interface{}) []map[string]interface{} {
	activeToolResponses := make(map[string]bool)
	for _, msg := range messages {
		if msg["role"] == "tool" {
			if id, ok := msg["tool_call_id"].(string); ok {
				activeToolResponses[id] = true
			}
		}
	}

	var cleanMessages []map[string]interface{}
	for _, msg := range messages {
		if msg["role"] == "assistant" {
			if tcs, ok := msg["tool_calls"]; ok {
				if tcSlice, ok := tcs.([]interface{}); ok {
					var validTCs []interface{}
					for _, tc := range tcSlice {
						if tcMap, ok := tc.(map[string]interface{}); ok {
							if id, ok := tcMap["id"].(string); ok {
								if activeToolResponses[id] {
									validTCs = append(validTCs, tc)
								}
							}
						}
					}
					if len(validTCs) > 0 {
						msg["tool_calls"] = validTCs
					} else {
						delete(msg, "tool_calls")
					}
				}
			}

			content, _ := msg["content"].(string)
			_, hasToolCalls := msg["tool_calls"]
			if strings.TrimSpace(content) == "" && !hasToolCalls {
				msg["content"] = "Aktion ausgeführt."
			}
		}

		if msg["role"] == "tool" {
			if id, ok := msg["tool_call_id"].(string); ok {
				hasMatchingCall := false
				for _, otherMsg := range messages {
					if otherMsg["role"] == "assistant" {
						if otherTCs, ok := otherMsg["tool_calls"].([]interface{}); ok {
							for _, tc := range otherTCs {
								if tcMap, ok := tc.(map[string]interface{}); ok {
									if otherId, ok := tcMap["id"].(string); ok && otherId == id {
										hasMatchingCall = true
										break
									}
								}
							}
						}
					}
				}
				if !hasMatchingCall {
					continue
				}
			}
		}

		cleanMessages = append(cleanMessages, msg)
	}

	return cleanMessages
}

func stripToolsFromMessages(messages []map[string]interface{}) []map[string]interface{} {
	var clean []map[string]interface{}
	for _, msg := range messages {
		if msg["role"] == "tool" {
			toolResult, _ := msg["content"].(string)
			copyMsg := map[string]interface{}{
				"role":    "user",
				"content": fmt.Sprintf("[Ergebnis von Aktion: %s]", toolResult),
			}
			clean = append(clean, copyMsg)
			continue
		}

		copyMsg := make(map[string]interface{})
		for k, v := range msg {
			if k != "tool_calls" {
				copyMsg[k] = v
			}
		}

		if msg["role"] == "assistant" {
			content, _ := msg["content"].(string)
			if tcs, ok := msg["tool_calls"]; ok {
				if tcSlice, ok := tcs.([]interface{}); ok {
					var tcTexts []string
					for _, tc := range tcSlice {
						if tcMap, ok := tc.(map[string]interface{}); ok {
							funcMap, _ := tcMap["function"].(map[string]interface{})
							name, _ := funcMap["name"].(string)
							args, _ := funcMap["arguments"].(string)
							tcTexts = append(tcTexts, fmt.Sprintf("[Aktion ausführen: %s mit Parametern %s]", name, args))
						}
					}
					if len(tcTexts) > 0 {
						if content != "" {
							content += "\n"
						}
						content += strings.Join(tcTexts, "\n")
					}
				}
			}
			copyMsg["content"] = content
		}

		content, _ := copyMsg["content"].(string)
		if strings.TrimSpace(content) == "" {
			copyMsg["content"] = "Aktion ausgeführt."
		}
		clean = append(clean, copyMsg)
	}
	return clean
}

func tag(name, value string) string {
	return fmt.Sprintf("<%s>\n%s\n</%s>", name, value, name)
}
