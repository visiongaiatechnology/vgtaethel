package agent

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type legacyToolEnvelope struct {
	Invoke legacyToolInvoke `xml:"tool_call>invoke"`
}

type legacyToolInvoke struct {
	Name       string                `xml:"name,attr"`
	Parameters []legacyToolParameter `xml:"parameter"`
}

type legacyToolParameter struct {
	Name  string `xml:"name,attr"`
	Value string `xml:",chardata"`
}

// promoteLegacyXMLToolCallFallback recovers the bounded XML tool dialect used
// by some DeepSeek-compatible endpoints. Only tools already narrowed for this
// run can be promoted; the normal policy and workspace jail still execute next.
func promoteLegacyXMLToolCallFallback(result *agentInferenceResult, run AgentRun) {
	if result == nil || len(result.ToolCalls) != 0 {
		return
	}
	raw := strings.TrimSpace(result.Text)
	lower := strings.ToLower(raw)
	if len(raw) == 0 || len(raw) > 16<<10 || !strings.Contains(lower, "<tool_console") {
		return
	}
	start := strings.Index(lower, "<tool_console")
	endMarker := "</tool_console>"
	end := strings.Index(lower[start:], endMarker)
	if start < 0 || end < 0 {
		return
	}
	raw = raw[start : start+end+len(endMarker)]
	var envelope legacyToolEnvelope
	if err := xml.Unmarshal([]byte(raw), &envelope); err != nil {
		return
	}
	name := strings.TrimSpace(envelope.Invoke.Name)
	allowed := false
	for _, candidate := range toolAllowlistForRun(run) {
		if candidate == name {
			allowed = true
			break
		}
	}
	if !allowed || len(envelope.Invoke.Parameters) == 0 || len(envelope.Invoke.Parameters) > 12 {
		return
	}
	arguments := make(map[string]interface{}, len(envelope.Invoke.Parameters))
	for _, parameter := range envelope.Invoke.Parameters {
		key := strings.TrimSpace(parameter.Name)
		value := strings.TrimSpace(parameter.Value)
		if key == "" || len(key) > 64 || strings.ContainsAny(key, "\x00\r\n") || len(value) > 8000 {
			return
		}
		switch key {
		case "max_files", "max_depth", "limit", "offset":
			number, err := strconv.Atoi(value)
			if err != nil {
				return
			}
			arguments[key] = number
		case "recursive", "include_hidden":
			boolean, err := strconv.ParseBool(value)
			if err != nil {
				return
			}
			arguments[key] = boolean
		case "args":
			var values []string
			if json.Unmarshal([]byte(value), &values) != nil {
				return
			}
			arguments[key] = values
		default:
			arguments[key] = value
		}
	}
	encoded, err := json.Marshal(arguments)
	if err != nil {
		return
	}
	result.ToolCalls = []AgentToolCall{{ID: fmt.Sprintf("fallback_xml_%d", time.Now().UnixNano()), Name: name, Arguments: encoded}}
	result.Text = ""
	result.Err = nil
}
