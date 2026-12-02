package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"go-aethel/agent"
	"go-aethel/security"
)

func streamChatResponse(w http.ResponseWriter, flusher http.Flusher, ok bool, resp *http.Response, req ChatRequest, useResponsesTransport, useGeminiNative, useClaudeAdapter, isDeepSeek, isGPTOSS bool) {
	loggedUsage := false
	var activeClaudeToolCalls []*ClaudeToolCallState

	// A native stream is in a different language than the client speaks, so it is
	// translated rather than forwarded. Without this branch the client would receive
	// events it does not understand and render an empty answer with no error.
	if useResponsesTransport || useGeminiNative {
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			fmt.Fprintf(w, "data: [SYSTEM ERROR]: Der Anbieter hat mit HTTP %d geantwortet.\n\n", resp.StatusCode)
			if ok {
				flusher.Flush()
			}
			return
		}
		emitter := newStreamEmitter(w, flusher, ok)
		emitter.logUsage = LogAPICall
		if useResponsesTransport {
			_, providerFailure, streamErr := translateResponsesStream(resp.Body, emitter, req.ModelID)
			if providerFailure != "" {
				fmt.Fprint(w, responsesFailureMessage(providerFailure))
			}
			if streamErr != nil {
				fmt.Fprint(w, "data: [SYSTEM ERROR]: Der Antwortstrom wurde unerwartet beendet.\n\n")
			}
		} else {
			if _, streamErr := translateGeminiStream(resp.Body, emitter, req.ModelID); streamErr != nil {
				fmt.Fprint(w, "data: [SYSTEM ERROR]: Der Antwortstrom wurde unerwartet beendet.\n\n")
			}
		}
		if ok {
			flusher.Flush()
		}
		return
	}

	reader := &sseLineReader{}
	buffer := make([]byte, 32<<10)

	for {
		n, err := resp.Body.Read(buffer)
		if n > 0 {
			lines, lineErr := reader.push(buffer[:n])
			if lineErr != nil {
				fmt.Fprintf(w, "data: [SYSTEM ERROR]: %v\n\n", lineErr)
				if ok {
					flusher.Flush()
				}
				return
			}

			for _, raw := range lines {
				line := strings.TrimSpace(string(raw))
				if line == "" {
					continue
				}
				if line == "data: [DONE]" {
					break
				}

				if strings.HasPrefix(line, "data: ") {
					jsonStr := strings.TrimPrefix(line, "data: ")

					if useClaudeAdapter {
						var chunk ClaudeChunk
						if err := json.Unmarshal([]byte(jsonStr), &chunk); err == nil {
							switch chunk.Type {
							case "content_block_start":
								if chunk.ContentBlock != nil && chunk.ContentBlock.Type == "tool_use" {
									activeClaudeToolCalls = append(activeClaudeToolCalls, &ClaudeToolCallState{
										Index: chunk.Index,
										ID:    chunk.ContentBlock.ID,
										Name:  chunk.ContentBlock.Name,
									})
								}
							case "content_block_delta":
								if chunk.Delta != nil {
									if chunk.Delta.Type == "text_delta" {
										content := chunk.Delta.Text
										content = strings.ReplaceAll(content, "\n", "[VGT_NL]")
										content = strings.ReplaceAll(content, "\r", "")
										fmt.Fprintf(w, "data: %s\n\n", content)
										if ok {
											flusher.Flush()
										}
									} else if chunk.Delta.Type == "thinking_delta" {
										thinking := strings.ReplaceAll(chunk.Delta.Thinking, "\n", "[VGT_NL]")
										thinking = strings.ReplaceAll(thinking, "\r", "")
										fmt.Fprintf(w, "data: [[THINKING]]:%s\n\n", thinking)
										if ok {
											flusher.Flush()
										}
									} else if chunk.Delta.Type == "input_json_delta" {
										var targetCall *ClaudeToolCallState
										for _, tc := range activeClaudeToolCalls {
											if tc.Index == chunk.Index {
												targetCall = tc
												break
											}
										}
										if targetCall != nil {
											targetCall.Arguments.WriteString(chunk.Delta.PartialJSON)
											deltaSlice := []map[string]interface{}{
												{
													"index": chunk.Index,
													"id":    targetCall.ID,
													"type":  "function",
													"function": map[string]interface{}{
														"name":      targetCall.Name,
														"arguments": chunk.Delta.PartialJSON,
													},
												},
											}
											deltaJSON, _ := json.Marshal(deltaSlice)
											fmt.Fprintf(w, "data: [[TOOL_DELTA]]:%s\n\n", string(deltaJSON))
											if ok {
												flusher.Flush()
											}
										}
									}
								}
							case "message_delta":
								if chunk.Usage != nil {
									if !loggedUsage {
										loggedUsage = true
										LogAPICall(req.ModelID, chunk.Usage.InputTokens, chunk.Usage.OutputTokens, 0)
									}
									usageJSON, _ := json.Marshal(map[string]interface{}{
										"prompt_tokens":     chunk.Usage.InputTokens,
										"completion_tokens": chunk.Usage.OutputTokens,
										"total_tokens":      chunk.Usage.InputTokens + chunk.Usage.OutputTokens,
									})
									fmt.Fprintf(w, "data: [[USAGE]]:%s\n\n", string(usageJSON))
									if ok {
										flusher.Flush()
									}
								}
							case "message_stop":
								if len(activeClaudeToolCalls) > 0 {
									fmt.Fprintf(w, "data: [[TOOL_COMMIT]]\n\n")
									if ok {
										flusher.Flush()
									}
								}
							}
						}
					} else {
						type DeltaCall struct {
							Index    int    `json:"index"`
							ID       string `json:"id,omitempty"`
							Type     string `json:"type,omitempty"`
							Function struct {
								Name      string `json:"name,omitempty"`
								Arguments string `json:"arguments,omitempty"`
							} `json:"function"`
						}
						type StreamChunk struct {
							Choices []struct {
								Delta struct {
									Content          string      `json:"content,omitempty"`
									Reasoning        string      `json:"reasoning,omitempty"`
									ReasoningContent string      `json:"reasoning_content,omitempty"`
									ToolCalls        []DeltaCall `json:"tool_calls,omitempty"`
								} `json:"delta"`
								FinishReason string `json:"finish_reason,omitempty"`
							} `json:"choices"`
							Usage *struct {
								PromptTokens          int `json:"prompt_tokens"`
								CompletionTokens      int `json:"completion_tokens"`
								TotalTokens           int `json:"total_tokens"`
								PromptCacheHitTokens  int `json:"prompt_cache_hit_tokens"`
								PromptCacheMissTokens int `json:"prompt_cache_miss_tokens"`
								PromptTokensDetails   *struct {
									CachedTokens int `json:"cached_tokens"`
								} `json:"prompt_tokens_details,omitempty"`
							} `json:"usage,omitempty"`
						}

						var chunk StreamChunk
						if err := json.Unmarshal([]byte(jsonStr), &chunk); err == nil {
							if chunk.Usage != nil {
								// The cached-token count must be resolved BEFORE the cost recorder
								// reads it. Vendors report it in one of two shapes — DeepSeek as
								// prompt_cache_hit_tokens, OpenAI and Groq as
								// prompt_tokens_details.cached_tokens — and the fallback that maps
								// the second onto the first used to run after the recorder. A
								// provider using the second shape was therefore billed as having
								// zero cached tokens, which overcharges on exactly the cache hits
								// the operator paid to create.
								if chunk.Usage.PromptTokensDetails != nil && chunk.Usage.PromptCacheHitTokens == 0 {
									chunk.Usage.PromptCacheHitTokens = chunk.Usage.PromptTokensDetails.CachedTokens
								}
								if !loggedUsage {
									loggedUsage = true
									LogAPICall(req.ModelID, chunk.Usage.PromptTokens, chunk.Usage.CompletionTokens, chunk.Usage.PromptCacheHitTokens)
								}
								usageJSON, _ := json.Marshal(chunk.Usage)
								fmt.Fprintf(w, "data: [[USAGE]]:%s\n\n", string(usageJSON))
								if ok {
									flusher.Flush()
								}
								if (isDeepSeek || isGPTOSS) && chunk.Usage.PromptTokens > 0 {
									go security.ProtectBackgroundTask("chat.cache_metrics", func() {
										agent.LogCacheMetrics(agent.DeepSeekUsage{
											PromptTokens:          chunk.Usage.PromptTokens,
											CompletionTokens:      chunk.Usage.CompletionTokens,
											TotalTokens:           chunk.Usage.TotalTokens,
											PromptCacheHitTokens:  chunk.Usage.PromptCacheHitTokens,
											PromptCacheMissTokens: chunk.Usage.PromptCacheMissTokens,
										})
									})
								}
							}

							if len(chunk.Choices) > 0 {
								choice := chunk.Choices[0]

								reasoningChunk := choice.Delta.ReasoningContent
								if reasoningChunk == "" {
									reasoningChunk = choice.Delta.Reasoning
								}
								if reasoningChunk != "" {
									reasoningChunk = strings.ReplaceAll(reasoningChunk, "\n", "[VGT_NL]")
									reasoningChunk = strings.ReplaceAll(reasoningChunk, "\r", "")
									fmt.Fprintf(w, "data: [[THINKING]]:%s\n\n", reasoningChunk)
									if ok {
										flusher.Flush()
									}
								}

								if choice.Delta.Content != "" {
									content := choice.Delta.Content
									content = strings.ReplaceAll(content, "\n", "[VGT_NL]")
									content = strings.ReplaceAll(content, "\r", "")
									fmt.Fprintf(w, "data: %s\n\n", content)
									if ok {
										flusher.Flush()
									}
								}

								if len(choice.Delta.ToolCalls) > 0 {
									toolCallJSON, _ := json.Marshal(choice.Delta.ToolCalls)
									fmt.Fprintf(w, "data: [[TOOL_DELTA]]:%s\n\n", string(toolCallJSON))
									if ok {
										flusher.Flush()
									}
								}

								if choice.FinishReason == "tool_calls" {
									fmt.Fprintf(w, "data: [[TOOL_COMMIT]]\n\n")
									if ok {
										flusher.Flush()
									}
								}
							}
						}
					}
				}
			}
		}

		if err != nil {
			if err == io.EOF {
				break
			}
			fmt.Fprintf(w, "data: [SYSTEM ERROR]: Stream break: %v\n\n", err)
			break
		}
	}

	currentSessionChangesMu.Lock()
	if len(currentSessionChanges) > 0 {
		changesJSON, _ := json.Marshal(currentSessionChanges)
		fmt.Fprintf(w, "data: [[FILE_CHANGES]]:%s\n\n", string(changesJSON))
		if ok {
			flusher.Flush()
		}
	}
	currentSessionChangesMu.Unlock()
}
