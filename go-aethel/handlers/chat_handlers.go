package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"go-aethel/provider"
)

func handleChat(w http.ResponseWriter, r *http.Request) {
	s, proceed := prepareChatRequest(w, r)
	if !proceed {
		return
	}
	req := s.req
	flusher, ok := s.flusher, s.flusherOK
	apiKey, dsKey := s.apiKey, s.dsKey
	geminiKey, claudeKey, openaiNativeKey := s.geminiKey, s.claudeKey, s.openaiNativeKey
	isOllama, isLocalOpenAI, isDeepSeek, isGemini, isClaude, isOpenAINative := s.isOllama, s.isLocalOpenAI, s.isDeepSeek, s.isGemini, s.isClaude, s.isOpenAINative
	useClaudeAdapter := s.useClaudeAdapter
	actualModelID := s.actualModelID
	isGPTOSS := strings.Contains(actualModelID, "gpt-oss")

	systemPromptText, rawMessages, messages := buildChatMessages(req, isDeepSeek, isOllama, actualModelID)
	payload, jsonBytes, useResponsesTransport, useGeminiNative, handled := buildChatAPIRequest(w, req, actualModelID, systemPromptText, rawMessages, messages, isDeepSeek, isGPTOSS, useClaudeAdapter, isOpenAINative, isGemini)
	if handled {
		return
	}
	targetURL := provider.GroqURL
	targetKey := apiKey
	if isDeepSeek {
		targetURL = provider.DeepSeekURL
		targetKey = dsKey
	} else if isOllama {
		targetURL = provider.OllamaChatCompletionsURL()
		targetKey = "ollama"
	} else if isLocalOpenAI {
		targetURL = provider.LocalOpenAIChatCompletionsURL()
		targetKey = s.localOpenAIKey
	} else if isGemini {
		targetURL = provider.GeminiURL
		targetKey = geminiKey
	} else if isClaude {
		targetURL = provider.ClaudeURL
		targetKey = claudeKey
	} else if isOpenAINative && useResponsesTransport {
		targetURL = responsesEndpoint
		targetKey = openaiNativeKey
	} else if isGemini && useGeminiNative {
		targetURL = geminiNativeEndpoint(actualModelID, true)
		targetKey = geminiKey
	} else if isOpenAINative {
		targetURL = provider.OpenAIURL
		targetKey = openaiNativeKey
	}

	httpClient := &http.Client{
		Timeout: 960 * time.Second,
	}

	var resp *http.Response
	var lastErr error
	maxRetries := 3

	for attempt := 1; attempt <= maxRetries; attempt++ {
		apiReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL, bytes.NewBuffer(jsonBytes))
		if err != nil {
			fmt.Fprintf(w, "data: [SYSTEM ERROR]: Request creation failed: %v\n\n", err)
			return
		}
		if targetKey != "" {
			apiReq.Header.Set("Authorization", "Bearer "+targetKey)
		}
		apiReq.Header.Set("Content-Type", "application/json")
		if useGeminiNative {
			// The native API authenticates with x-goog-api-key, not a bearer token.
			// Sending the bearer header instead would return an unauthenticated error
			// that looks like a missing key.
			apiReq.Header.Del("Authorization")
			apiReq.Header.Set("x-goog-api-key", targetKey)
		}
		if useClaudeAdapter {
			apiReq.Header.Del("Authorization")
			apiReq.Header.Set("x-api-key", targetKey)
			apiReq.Header.Set("anthropic-version", "2023-06-01")
		}

		resp, err = httpClient.Do(apiReq)
		if err == nil {
			lastErr = nil
			break
		}

		lastErr = err
		log.Printf("[RETRY] Connection failed (attempt %d/%d): %v", attempt, maxRetries, err)

		if attempt < maxRetries {
			fmt.Fprintf(w, "data: [SYSTEM WARNING]: Connection dropped. Retrying (Attempt %d/%d)... \n\n", attempt+1, maxRetries)
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			time.Sleep(time.Duration(attempt) * 800 * time.Millisecond)
		}
	}

	if resp == nil {
		fmt.Fprintf(w, "data: [SYSTEM ERROR]: Connection failed after %d attempts: %v\n\n", maxRetries, lastErr)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		bodyStr := string(bodyBytes)

		bodyLower := strings.ToLower(bodyStr)
		isToolError := strings.Contains(bodyLower, "does not support tools") ||
			strings.Contains(bodyLower, "tool_choice") ||
			strings.Contains(bodyLower, "does not support function") ||
			strings.Contains(bodyLower, "tools are not supported") ||
			strings.Contains(bodyLower, "tool calling") ||
			strings.Contains(bodyLower, "unsupported parameter") ||
			strings.Contains(bodyLower, "unknown parameter") ||
			strings.Contains(bodyLower, "unsupported field") ||
			strings.Contains(bodyLower, "invalid parameter") ||
			strings.Contains(bodyLower, "not support") ||
			resp.StatusCode == http.StatusBadRequest

		if isToolError && req.UseTools {
			log.Print("[TOOL FALLBACK] Selected core does not support tools. Retrying without tools.")
			fmt.Fprint(w, "data: [SYSTEM WARNING]: Der ausgewählte Core unterstützt keine Tools. Die Anfrage läuft ohne Tools weiter.\n\n")
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}

			delete(payload, "tools")
			delete(payload, "tool_choice")
			payload["messages"] = stripToolsFromMessages(messages)

			retryBytes, err := json.Marshal(payload)
			if err == nil {
				retryReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL, bytes.NewBuffer(retryBytes))
				if err == nil {
					retryReq.Header.Set("Authorization", "Bearer "+targetKey)
					retryReq.Header.Set("Content-Type", "application/json")

					retryResp, err := httpClient.Do(retryReq)
					if err == nil && retryResp.StatusCode == http.StatusOK {
						resp = retryResp
						defer resp.Body.Close()
						goto processStream
					}
					if err == nil {
						bodyBytes, _ = io.ReadAll(retryResp.Body)
						bodyStr = string(bodyBytes)
						resp = retryResp
						defer resp.Body.Close()
					}
				}
			}
		}

		provider := "GROQ"
		if isDeepSeek {
			provider = "DEEPSEEK"
		} else if isOllama {
			provider = "OLLAMA"
		} else if isLocalOpenAI {
			provider = "LOCAL OPENAI"
		} else if isGemini {
			provider = "GEMINI"
		} else if isClaude {
			provider = "CLAUDE"
		} else if isOpenAINative {
			provider = "OPENAI"
		}
		safeDetail := bodyStr
		if targetKey != "" {
			safeDetail = strings.ReplaceAll(safeDetail, targetKey, "[REDACTED]")
		}
		safeDetail = strings.Join(strings.Fields(safeDetail), " ")
		if len([]rune(safeDetail)) > 700 {
			safeDetail = string([]rune(safeDetail)[:700]) + "…"
		}
		log.Printf("[%s API ERROR %d] %s", provider, resp.StatusCode, safeDetail)
		fmt.Fprintf(w, "data: [%s API ERROR %d]: %s\n\n", provider, resp.StatusCode, safeDetail)
		if ok {
			flusher.Flush()
		}
		return
	}
processStream:
	streamChatResponse(w, flusher, ok, resp, req, useResponsesTransport, useGeminiNative, useClaudeAdapter, isDeepSeek, isGPTOSS)
}
