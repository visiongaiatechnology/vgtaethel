package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ParseAgentSSE reassembles streamed agent SSE into text/tool calls/usage.
func ParseAgentSSE(stream string) agentInferenceResult {
	return parseAgentSSE(stream)
}

func parseAgentSSE(stream string) agentInferenceResult {
	type buffer struct {
		ID, Name, Args string
		Index          int
	}
	buffers := map[int]*buffer{}
	result := agentInferenceResult{}
	scanner := bufio.NewScanner(strings.NewReader(stream))
	scanner.Buffer(make([]byte, 4096), 8*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimPrefix(line, "data:")
		if strings.HasPrefix(data, " ") {
			data = data[1:]
		}
		switch {
		case strings.HasPrefix(data, "[[THINKING]]:"):
			result.Thinking += strings.ReplaceAll(strings.TrimPrefix(data, "[[THINKING]]:"), "[VGT_NL]", "\n")
		case strings.HasPrefix(data, "[[USAGE]]:"):
			var usage struct {
				PromptTokens         int `json:"prompt_tokens"`
				CompletionTokens     int `json:"completion_tokens"`
				PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"`
			}
			if json.Unmarshal([]byte(strings.TrimPrefix(data, "[[USAGE]]:")), &usage) == nil {
				result.InputTokens = usage.PromptTokens
				result.OutputTokens = usage.CompletionTokens
				result.CachedTokens = usage.PromptCacheHitTokens
			}
		case strings.HasPrefix(data, "[[TOOL_DELTA]]:"):
			var deltas []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			}
			if json.Unmarshal([]byte(strings.TrimPrefix(data, "[[TOOL_DELTA]]:")), &deltas) == nil {
				for _, delta := range deltas {
					current := buffers[delta.Index]
					if current == nil {
						current = &buffer{Index: delta.Index}
						buffers[delta.Index] = current
					}
					if delta.ID != "" {
						current.ID = delta.ID
					}
					if delta.Function.Name != "" {
						current.Name = delta.Function.Name
					}
					current.Args += delta.Function.Arguments
				}
			}
		case strings.HasPrefix(data, "[SYSTEM ERROR]") || strings.Contains(data, " API ERROR "):
			result.Err = errors.New(data)
		case strings.HasPrefix(data, "[[") || strings.HasPrefix(data, "[SYSTEM WARNING]"):
			continue
		default:
			result.Text += strings.ReplaceAll(data, "[VGT_NL]", "\n")
		}
	}
	if err := scanner.Err(); err != nil {
		result.Err = err
	}
	indices := make([]int, 0, len(buffers))
	for index := range buffers {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	for _, index := range indices {
		call := buffers[index]
		arguments := json.RawMessage(call.Args)
		if call.ID == "" || call.Name == "" || !json.Valid(arguments) {
			result.Err = fmt.Errorf("provider emitted an invalid tool call")
			return result
		}
		result.ToolCalls = append(result.ToolCalls, AgentToolCall{ID: call.ID, Name: call.Name, Arguments: arguments})
	}
	return result
}

// promoteJSONTextToolCallsFallback parses a JSON array or single object representing
// tool calls directly from the assistant's text response when native tool calling is bypassed.
func promoteJSONTextToolCallsFallback(result *agentInferenceResult) {
	if result == nil || len(result.ToolCalls) != 0 {
		return
	}
	raw := strings.TrimSpace(result.Text)
	if raw == "" {
		return
	}

	// Strip markdown code block formatting if present
	if strings.HasPrefix(raw, "```") {
		lines := strings.Split(raw, "\n")
		var codeLines []string
		for _, line := range lines {
			trimmedLine := strings.TrimSpace(line)
			if strings.HasPrefix(trimmedLine, "```") {
				continue
			}
			codeLines = append(codeLines, line)
		}
		raw = strings.TrimSpace(strings.Join(codeLines, "\n"))
	}

	// Try parsing it as a JSON array first
	if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		// 1. Try parsing as checklist steps fallback first
		var steps []struct {
			Text   string `json:"text"`
			Status string `json:"status"`
		}
		if json.Unmarshal([]byte(raw), &steps) == nil && len(steps) > 0 && steps[0].Text != "" {
			args := map[string]interface{}{"steps": steps}
			encoded, err := json.Marshal(args)
			if err == nil {
				result.ToolCalls = []AgentToolCall{{
					ID:        fmt.Sprintf("fallback_checklist_%d", time.Now().Unix()),
					Name:      "task_set_checklist",
					Arguments: encoded,
				}}
				result.Text = ""
				result.Err = nil
				return
			}
		}

		// 2. Otherwise try parsing as a list of tool calls
		var list []struct {
			Name      string          `json:"name"`
			ToolName  string          `json:"tool_name"`
			Arguments json.RawMessage `json:"arguments"`
			Args      json.RawMessage `json:"args"`
			Params    json.RawMessage `json:"parameters"`
		}
		if json.Unmarshal([]byte(raw), &list) == nil && len(list) > 0 {
			var calls []AgentToolCall
			for i, item := range list {
				name := item.Name
				if name == "" {
					name = item.ToolName
				}
				args := item.Arguments
				if len(args) == 0 {
					args = item.Args
				}
				if len(args) == 0 {
					args = item.Params
				}
				if name != "" && len(args) > 0 {
					calls = append(calls, AgentToolCall{
						ID:        fmt.Sprintf("fallback_array_%d_%d", time.Now().Unix(), i),
						Name:      name,
						Arguments: args,
					})
				}
			}
			if len(calls) > 0 {
				result.ToolCalls = calls
				result.Text = ""
				result.Err = nil
				return
			}
		}
	}

	// NOTE: A raw-text heuristic that turned `"name.ext" <prose>` into an
	// fs_write_file call was removed. It converted ordinary assistant answers
	// into file writes with the whole remaining answer as content, which both
	// corrupted repositories and masked the real objective. File mutations are
	// only ever executed when the provider emits a native tool call.

	// Try parsing it as a single JSON object
	if strings.HasPrefix(raw, "{") && strings.HasSuffix(raw, "}") {
		var item struct {
			Name      string          `json:"name"`
			ToolName  string          `json:"tool_name"`
			Arguments json.RawMessage `json:"arguments"`
			Args      json.RawMessage `json:"args"`
			Params    json.RawMessage `json:"parameters"`
		}
		if json.Unmarshal([]byte(raw), &item) == nil {
			name := item.Name
			if name == "" {
				name = item.ToolName
			}
			args := item.Arguments
			if len(args) == 0 {
				args = item.Args
			}
			if len(args) == 0 {
				args = item.Params
			}
			if name != "" && len(args) > 0 {
				result.ToolCalls = []AgentToolCall{{
					ID:        fmt.Sprintf("fallback_object_%d", time.Now().Unix()),
					Name:      name,
					Arguments: args,
				}}
				result.Text = ""
				result.Err = nil
				return
			}
		}
	}
}
