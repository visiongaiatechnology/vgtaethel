// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"go-aethel/provider"
)

// ═══════════════════════════════════════════════════════════════════════════
// RESPONSES TRANSPORT CONTRACT
// ═══════════════════════════════════════════════════════════════════════════
//
// The wire format is the specification here. A field name that is one word off does
// not degrade — the vendor rejects the request, and the operator sees a failed turn.
// These tests therefore assert field names and nesting, not just that a payload was
// produced.

// TestResponsesRoutingFollowsTheCapabilityMatrix covers the rule that decides which
// transport a request uses. It is derived from the matrix so a model added with the
// same constraint routes correctly without editing the router.
func TestResponsesRoutingFollowsTheCapabilityMatrix(t *testing.T) {
	// Astra and Sol cannot carry tools on Chat Completions at all.
	for _, model := range []string{"openai-native/gpt-6-astra", "openai-native/gpt-6.1-sol"} {
		if !needsResponsesTransport(model, true) {
			t.Errorf("%s with tools must route to the Responses API", model)
		}
		// Without tools the older transport serves them, and staying on it keeps the
		// blast radius of the newer one small.
		if needsResponsesTransport(model, false) {
			t.Errorf("%s without tools should stay on Chat Completions", model)
		}
	}
	// Luna can use tools on Chat Completions when reasoning is off, so it must not be
	// moved onto the new transport.
	if needsResponsesTransport("openai-native/gpt-6-luna", true) {
		t.Error("Luna does not require the Responses API; routing it there is unnecessary risk")
	}
	// No other provider is affected by an OpenAI constraint.
	for _, model := range []string{"claude/claude-opus-5-5", "deepseek/deepseek-flash", "gemini/gemini-3.8-flash", "openai/gpt-oss-120b"} {
		if needsResponsesTransport(model, true) {
			t.Errorf("%s has no Responses requirement and must not be routed there", model)
		}
	}
}

// TestResponsesPayloadUsesTheResponsesFieldNames is the core wire contract. Every
// assertion here is a field name that differs from Chat Completions.
func TestResponsesPayloadUsesTheResponsesFieldNames(t *testing.T) {
	messages := []map[string]interface{}{
		{"role": "user", "content": "Analysiere diese Lage."},
	}
	tools := []map[string]interface{}{
		{"type": "function", "function": map[string]interface{}{
			"name":        "web_fetch",
			"description": "Ruft eine URL ab.",
			"parameters":  map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		}},
	}
	body, err := buildResponsesPayload("gpt-6.1-sol", "SYSTEMKONTRAKT", messages, tools,
		ChatRequest{ReasoningEffort: "high", MaxTokens: 8000}, true)
	if err != nil {
		t.Fatalf("payload could not be built: %v", err)
	}
	if err := responsesPayloadIsValid(body); err != nil {
		t.Fatalf("payload is not a valid Responses request: %v", err)
	}

	var decoded map[string]interface{}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}

	// The system prompt is `instructions`, a top-level string — not a message.
	if decoded["instructions"] != "SYSTEMKONTRAKT" {
		t.Errorf("instructions is %v, want the system prompt", decoded["instructions"])
	}
	if _, wrong := decoded["messages"]; wrong {
		t.Error("the payload carries `messages`, which is the Chat Completions shape")
	}
	// The output limit is `max_output_tokens`, not `max_tokens`.
	if decoded["max_output_tokens"] != float64(8000) {
		t.Errorf("max_output_tokens is %v, want 8000", decoded["max_output_tokens"])
	}
	if _, wrong := decoded["max_tokens"]; wrong {
		t.Error("the payload carries `max_tokens`, which this endpoint does not accept")
	}
	// Reasoning is nested with an `effort` key, not a flat `reasoning_effort`.
	reasoning, ok := decoded["reasoning"].(map[string]interface{})
	if !ok {
		t.Fatalf("reasoning is not an object: %v", decoded["reasoning"])
	}
	if reasoning["effort"] != "high" {
		t.Errorf("reasoning.effort is %v, want high", reasoning["effort"])
	}
	if _, wrong := decoded["reasoning_effort"]; wrong {
		t.Error("the payload carries a flat reasoning_effort, which belongs to Chat Completions")
	}

	// Tools are flat: name and parameters at the top level.
	rawTools, ok := decoded["tools"].([]interface{})
	if !ok || len(rawTools) != 1 {
		t.Fatalf("tools are %v, want one entry", decoded["tools"])
	}
	tool, _ := rawTools[0].(map[string]interface{})
	if tool["name"] != "web_fetch" {
		t.Errorf("the tool name is not at the top level: %v", tool)
	}
	if _, nested := tool["function"]; nested {
		t.Error("the tool carries a nested `function` object, which is the Chat Completions shape")
	}
	if tool["parameters"] == nil {
		t.Error("the tool has no parameters schema")
	}
}

// TestResponsesPayloadStatesCaching covers the field that makes the cache reviewable
// rather than inferred. These models cache by themselves, but an unstated mode is one
// nobody can check.
func TestResponsesPayloadStatesCaching(t *testing.T) {
	body, err := buildResponsesPayload("gpt-6.1-sol", "S",
		[]map[string]interface{}{{"role": "user", "content": "x"}}, nil,
		ChatRequest{MaxTokens: 1000}, true)
	if err != nil {
		t.Fatalf("payload could not be built: %v", err)
	}
	var decoded map[string]interface{}
	_ = json.Unmarshal(body, &decoded)
	cache, ok := decoded["prompt_cache_options"].(map[string]interface{})
	if !ok {
		t.Fatal("the payload states no prompt_cache_options")
	}
	if cache["mode"] != "implicit" {
		t.Errorf("cache mode is %v, want implicit", cache["mode"])
	}
	if cache["ttl"] != "30m" {
		t.Errorf("cache ttl is %v, want 30m, the only value the vendor documents", cache["ttl"])
	}
}

// TestProModeIsNotFoldedIntoEffort covers the second, independent axis. Treating "pro"
// as a depth would send an effort the model does not accept.
func TestProModeIsNotFoldedIntoEffort(t *testing.T) {
	body, err := buildResponsesPayload("gpt-6.1-sol", "S",
		[]map[string]interface{}{{"role": "user", "content": "x"}}, nil,
		ChatRequest{ReasoningEffort: "high", ReasoningMode: "pro", MaxTokens: 1000}, true)
	if err != nil {
		t.Fatalf("payload could not be built: %v", err)
	}
	var decoded map[string]interface{}
	_ = json.Unmarshal(body, &decoded)
	reasoning, _ := decoded["reasoning"].(map[string]interface{})
	if reasoning["effort"] != "high" {
		t.Errorf("effort is %v, want high — pro must not replace the depth", reasoning["effort"])
	}
	if reasoning["mode"] != "pro" {
		t.Errorf("mode is %v, want pro on its own axis", reasoning["mode"])
	}
}

// TestSystemMessageIsNotSentAsAnInputMessage keeps the system prompt from being sent
// twice, once as instructions and once as an input message.
func TestSystemMessageIsNotSentAsAnInputMessage(t *testing.T) {
	messages := []map[string]interface{}{
		{"role": "system", "content": "sollte nicht als Nachricht erscheinen"},
		{"role": "user", "content": "Frage"},
	}
	body, err := buildResponsesPayload("gpt-6.1-sol", "KONTRAKT", messages, nil,
		ChatRequest{MaxTokens: 1000}, true)
	if err != nil {
		t.Fatalf("payload could not be built: %v", err)
	}
	if strings.Contains(string(body), "sollte nicht als Nachricht erscheinen") {
		t.Error("the system message was sent as an input message as well as instructions")
	}
}

// TestVisionContentIsConvertedNotDropped covers the silent-loss case: a request that
// lost its image would answer about nothing and look like a model failure.
func TestVisionContentIsConvertedNotDropped(t *testing.T) {
	messages := []map[string]interface{}{
		{"role": "user", "content": []interface{}{
			map[string]interface{}{"type": "text", "text": "Was ist das?"},
			map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": "data:image/png;base64,AAAA"}},
		}},
	}
	body, err := buildResponsesPayload("gpt-6.1-sol", "S", messages, nil,
		ChatRequest{MaxTokens: 1000}, true)
	if err != nil {
		t.Fatalf("payload could not be built: %v", err)
	}
	if !strings.Contains(string(body), "input_image") {
		t.Error("the image was dropped; it must become an input_image content part")
	}
	if !strings.Contains(string(body), "data:image/png;base64,AAAA") {
		t.Error("the image URL did not survive the conversion")
	}
}

// TestTemperatureIsOmittedAlongsideReasoning covers a rejection the vendor documents:
// a temperature together with reasoning effort fails the request.
func TestTemperatureIsOmittedAlongsideReasoning(t *testing.T) {
	body, err := buildResponsesPayload("gpt-6.1-sol", "S",
		[]map[string]interface{}{{"role": "user", "content": "x"}}, nil,
		ChatRequest{ReasoningEffort: "high", Temperature: 0.7, MaxTokens: 1000}, true)
	if err != nil {
		t.Fatalf("payload could not be built: %v", err)
	}
	if strings.Contains(string(body), "temperature") {
		t.Error("a temperature was sent alongside reasoning effort, which the vendor rejects")
	}

	// Sol has a provider default of medium, so reasoning is active even when the
	// caller stated no effort — and a temperature is therefore still rejected. The
	// transport surviving a temperature is only meaningful on a model where thinking
	// is genuinely off.
	body, err = buildResponsesPayload("openai-native/gpt-6-luna", "S",
		[]map[string]interface{}{{"role": "user", "content": "x"}}, nil,
		ChatRequest{ReasoningEffort: "none", Temperature: 0.7, MaxTokens: 1000}, true)
	if err != nil {
		t.Fatalf("payload could not be built: %v", err)
	}
	if !strings.Contains(string(body), "temperature") {
		t.Error("a temperature was dropped from a request whose reasoning is switched off")
	}
}

// TestResponsesStreamAssemblesTextAndUsage covers the event names. These differ from
// Chat Completions entirely, so a parser that looked for choices[].delta would return
// an empty answer and no error.
func TestResponsesStreamAssemblesTextAndUsage(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"Die "}`,
		``,
		`data: {"type":"response.output_text.delta","delta":"Lage "}`,
		``,
		`data: {"type":"response.output_text.delta","delta":"ist ruhig."}`,
		``,
		`data: {"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":1200,"output_tokens":40,"input_tokens_details":{"cached_tokens":1000}}}}`,
		``,
	}, "\n")

	var streamed strings.Builder
	result, err := consumeResponsesStream(strings.NewReader(stream), func(delta string) {
		streamed.WriteString(delta)
	})
	if err != nil {
		t.Fatalf("stream could not be consumed: %v", err)
	}
	if result.Text != "Die Lage ist ruhig." {
		t.Errorf("assembled text is %q, want the full answer", result.Text)
	}
	if streamed.String() != result.Text {
		t.Errorf("the incremental callback produced %q, the result holds %q", streamed.String(), result.Text)
	}
	if result.InputTokens != 1200 || result.OutputTokens != 40 || result.CachedTokens != 1000 {
		t.Errorf("usage was not read: in=%d out=%d cached=%d", result.InputTokens, result.OutputTokens, result.CachedTokens)
	}
	if result.ResponseID != "resp_1" {
		t.Errorf("response id is %q", result.ResponseID)
	}
}

// TestResponsesStreamAssemblesSplitToolArguments covers the case that breaks a naive
// parser: arguments arrive as deltas keyed by item id, and two parallel calls must not
// be interleaved.
func TestResponsesStreamAssemblesSplitToolArguments(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"type":"response.output_item.added","item":{"id":"item_a","type":"function_call","name":"web_fetch","call_id":"call_a"},"item_id":"item_a"}`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"item_a","delta":"{\"url\":\"https://exa"}`,
		`data: {"type":"response.output_item.done","item":{"id":"item_b","type":"function_call","name":"web_research","call_id":"call_b","arguments":"{\"url\":\"https://b\"}"},"item_id":"item_b"}`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"item_a","delta":"mple.com\"}"}`,
		`data: {"type":"response.completed","response":{"id":"resp_2","status":"completed"}}`,
	}, "\n")

	result, err := consumeResponsesStream(strings.NewReader(stream), nil)
	if err != nil {
		t.Fatalf("stream could not be consumed: %v", err)
	}
	if len(result.ToolCalls) != 2 {
		t.Fatalf("expected two tool calls, got %d: %+v", len(result.ToolCalls), result.ToolCalls)
	}
	byName := map[string]responsesToolCall{}
	for _, call := range result.ToolCalls {
		byName[call.Name] = call
	}
	if got := byName["web_fetch"].Arguments; got != `{"url":"https://example.com"}` {
		t.Errorf("split arguments were not reassembled: %q", got)
	}
	if got := byName["web_research"].Arguments; got != `{"url":"https://b"}` {
		t.Errorf("an item that carried its own arguments was not used: %q", got)
	}
}

// TestResponsesStreamSurvivesUnknownEvents covers forward compatibility. The stream
// carries events this build may not know, and failing on one would break the turn on a
// vendor update that changed nothing that matters.
func TestResponsesStreamSurvivesUnknownEvents(t *testing.T) {
	stream := strings.Join([]string{
		`: keep-alive comment`,
		`data: {"type":"response.some_future_event","delta":"ignored"}`,
		`data: not json at all`,
		``,
		`data: {"type":"response.output_text.delta","delta":"Antwort"}`,
		`data: {"type":"response.completed","response":{"id":"r","status":"completed"}}`,
	}, "\n")
	result, err := consumeResponsesStream(strings.NewReader(stream), nil)
	if err != nil {
		t.Fatalf("an unknown event aborted the stream: %v", err)
	}
	if result.Text != "Antwort" {
		t.Errorf("text is %q, want Antwort", result.Text)
	}
}

// TestResponsesStreamTreatsAnEmbeddedErrorAsFailure covers the failure the vendor
// reports inside a completed event. Treating it as success would persist an empty
// answer as if it were an answer.
func TestResponsesStreamTreatsAnEmbeddedErrorAsFailure(t *testing.T) {
	stream := `data: {"type":"response.completed","response":{"id":"r","status":"failed","error":{"code":"server_error","message":"upstream failed"}}}`
	result, err := consumeResponsesStream(strings.NewReader(stream), nil)
	if err != nil {
		t.Fatalf("stream could not be consumed: %v", err)
	}
	if result.ProviderFailure == "" {
		t.Error("an error reported inside the completed event was treated as success")
	}
}

// TestResponsesPayloadRefusesAnEmptyRequest keeps a request with no input from being
// sent, because the endpoint rejects it and the failure would be opaque.
func TestResponsesPayloadRefusesAnEmptyRequest(t *testing.T) {
	if _, err := buildResponsesPayload("gpt-6.1-sol", "S", nil, nil, ChatRequest{}, true); err == nil {
		t.Error("a payload with no input messages was built instead of refused")
	}
	if _, err := buildResponsesPayload("", "S", []map[string]interface{}{{"role": "user", "content": "x"}}, nil, ChatRequest{}, true); err == nil {
		t.Error("a payload with no model was built instead of refused")
	}
}

// TestResponsesEffortComesFromTheMatrix keeps this transport from inventing a level.
// Astra has no provider default, so an unstated effort must stay unstated rather than
// being filled with a plausible value.
func TestResponsesEffortComesFromTheMatrix(t *testing.T) {
	body, err := buildResponsesPayload("openai-native/gpt-6-astra", "S",
		[]map[string]interface{}{{"role": "user", "content": "x"}}, nil,
		ChatRequest{MaxTokens: 1000}, true)
	if err != nil {
		t.Fatalf("payload could not be built: %v", err)
	}
	var decoded map[string]interface{}
	_ = json.Unmarshal(body, &decoded)
	if reasoning, present := decoded["reasoning"]; present {
		if object, ok := reasoning.(map[string]interface{}); ok {
			if object["effort"] != nil && object["effort"] != "" {
				t.Errorf("Astra received an invented effort %v, but it has no provider default", object["effort"])
			}
		}
	}
	// The matrix must agree that Astra has no default, or this test is asserting the
	// wrong thing.
	capability, _ := provider.ReasoningCapabilityFor("openai-native/gpt-6-astra")
	if capability.Default != "" {
		t.Error("the matrix now gives Astra a default, so this test needs revisiting")
	}
}
