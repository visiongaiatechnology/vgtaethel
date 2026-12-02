// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// ═══════════════════════════════════════════════════════════════════════════
// NATIVE TRANSPORT CONTRACT
// ═══════════════════════════════════════════════════════════════════════════
//
// The translations in this package exist because the client understands exactly one
// protocol. A translator that produces the wrong bytes does not fail loudly — the
// client renders nothing and the turn looks like a model that said nothing. These
// tests assert the emitted bytes, not that a function returned.

// recordingEmitter captures the client protocol for inspection.
type recordingEmitter struct {
	Events []string
}

func (r *recordingEmitter) write(value string) { r.Events = append(r.Events, value) }

func newRecordingEmitter() (*streamEmitter, *recordingEmitter) {
	recorder := &recordingEmitter{}
	return &streamEmitter{
		writer: writerFunc(recorder.write),
		// A no-op recorder: the real one persists a cost record into the runtime
		// workspace, which a unit test must not do.
		logUsage: func(string, int, int, int) {},
	}, recorder
}

type writerFunc func(string)

func (f writerFunc) Write(p []byte) (int, error) {
	f(string(p))
	return len(p), nil
}

// TestResponsesStreamTranslationSpeaksTheClientProtocol is the core contract: the
// client protocol, byte for byte.
func TestResponsesStreamTranslationSpeaksTheClientProtocol(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"Zeile eins\nZeile zwei"}`,
		`data: {"type":"response.reasoning_summary_text.delta","delta":"Ich prüfe."}`,
		`data: {"type":"response.completed","response":{"id":"r","status":"completed","usage":{"input_tokens":900,"output_tokens":20,"input_tokens_details":{"cached_tokens":800}}}}`,
	}, "\n")

	emitter, recorder := newRecordingEmitter()
	if _, _, err := translateResponsesStream(strings.NewReader(stream), emitter, "gpt-6.1-sol"); err != nil {
		t.Fatalf("translation failed: %v", err)
	}
	joined := strings.Join(recorder.Events, "")

	// A raw newline inside a data line would truncate the answer at the paragraph
	// break, because the client splits events on line boundaries.
	if !strings.Contains(joined, "data: Zeile eins[VGT_NL]Zeile zwei\n\n") {
		t.Errorf("text was not escaped into the client protocol:\n%s", joined)
	}
	if !strings.Contains(joined, "data: [[THINKING]]:Ich prüfe.\n\n") {
		t.Errorf("reasoning was not emitted on the thinking channel:\n%s", joined)
	}
	if !strings.Contains(joined, "data: [[USAGE]]:") {
		t.Errorf("usage was not emitted:\n%s", joined)
	}
	if !strings.Contains(joined, `"prompt_cache_hit_tokens":800`) {
		t.Errorf("the cached token count did not survive into the usage event:\n%s", joined)
	}
	if !strings.HasSuffix(joined, "data: [DONE]\n\n") {
		t.Errorf("the stream was not terminated:\n%s", joined)
	}
}

// TestResponsesToolCallsBecomeClientDeltas covers the shape the client accumulator
// expects: an index, an id, and a function with name and arguments.
func TestResponsesToolCallsBecomeClientDeltas(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"type":"response.output_item.added","item":{"id":"item_a","type":"function_call","name":"web_fetch","call_id":"call_a"}}`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"item_a","delta":"{\"url\":\"https://example.com\"}"}`,
		`data: {"type":"response.output_item.done","item":{"id":"item_a","type":"function_call","name":"web_fetch","call_id":"call_a"}}`,
		`data: {"type":"response.completed","response":{"id":"r","status":"completed"}}`,
	}, "\n")

	emitter, recorder := newRecordingEmitter()
	calls, _, err := translateResponsesStream(strings.NewReader(stream), emitter, "gpt-6.1-sol")
	if err != nil {
		t.Fatalf("translation failed: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("expected one assembled call, got %d", len(calls))
	}
	if calls[0].Name != "web_fetch" || calls[0].Arguments != `{"url":"https://example.com"}` {
		t.Errorf("the call was not assembled correctly: %+v", calls[0])
	}

	joined := strings.Join(recorder.Events, "")
	if !strings.Contains(joined, "data: [[TOOL_DELTA]]:") {
		t.Fatalf("no tool delta was emitted:\n%s", joined)
	}
	if !strings.Contains(joined, "data: [[TOOL_COMMIT]]\n\n") {
		t.Errorf("the tool calls were never committed:\n%s", joined)
	}

	// The delta payload must be the Chat Completions delta shape, because that is what
	// the client accumulates.
	start := strings.Index(joined, "[[TOOL_DELTA]]:")
	line := joined[start+len("[[TOOL_DELTA]]:"):]
	line = line[:strings.Index(line, "\n")]
	var deltas []map[string]interface{}
	if err := json.Unmarshal([]byte(line), &deltas); err != nil {
		t.Fatalf("the tool delta is not valid JSON: %v (%s)", err, line)
	}
	first := deltas[0]
	if first["index"] != float64(0) || first["type"] != "function" {
		t.Errorf("delta shape is wrong: %+v", first)
	}
	fn, _ := first["function"].(map[string]interface{})
	if fn["name"] != "web_fetch" {
		t.Errorf("the function name is missing from the delta: %+v", first)
	}
}

// TestNoToolCommitWithoutToolCalls guards against telling the client to execute an
// empty tool list, which would start a loop over nothing.
func TestNoToolCommitWithoutToolCalls(t *testing.T) {
	stream := `data: {"type":"response.output_text.delta","delta":"Nur Text"}`
	emitter, recorder := newRecordingEmitter()
	if _, _, err := translateResponsesStream(strings.NewReader(stream), emitter, "m"); err != nil {
		t.Fatalf("translation failed: %v", err)
	}
	if strings.Contains(strings.Join(recorder.Events, ""), "[[TOOL_COMMIT]]") {
		t.Error("a tool commit was emitted for a turn that requested no tools")
	}
}

// TestResponsesProviderFailureIsSurfaced covers an error reported inside a completed
// event. Swallowing it would persist an empty answer as if it were an answer.
func TestResponsesProviderFailureIsSurfaced(t *testing.T) {
	stream := `data: {"type":"response.completed","response":{"id":"r","status":"failed","error":{"code":"server_error","message":"upstream exploded"}}}`
	emitter, _ := newRecordingEmitter()
	_, failure, err := translateResponsesStream(strings.NewReader(stream), emitter, "m")
	if err != nil {
		t.Fatalf("translation failed: %v", err)
	}
	if failure == "" {
		t.Fatal("a provider failure inside the stream was not surfaced")
	}
	message := responsesFailureMessage(failure)
	if !strings.HasPrefix(message, "data: [SYSTEM ERROR]: ") {
		t.Errorf("the failure was not rendered into the client error channel: %q", message)
	}
}

// ═══════════════════════════════════════════════════════════════════════════
// GEMINI NATIVE
// ═══════════════════════════════════════════════════════════════════════════

// TestGeminiRoutingOnlyForToolCalling keeps the native path narrow. The compatibility
// endpoint already works, so it is only left where it cannot serve the request.
func TestGeminiRoutingOnlyForToolCalling(t *testing.T) {
	if !needsGeminiNativeTransport("gemini/gemini-3.8-flash", true) {
		t.Error("Gemini with tools must use the native API, because signatures have no representation on the compatibility layer")
	}
	if needsGeminiNativeTransport("gemini/gemini-3.8-flash", false) {
		t.Error("Gemini without tools should stay on the proven compatibility endpoint")
	}
	for _, model := range []string{"openai-native/gpt-6.1-sol", "claude/claude-opus-5-5", "deepseek/deepseek-flash", "openai/gpt-oss-120b"} {
		if needsGeminiNativeTransport(model, true) {
			t.Errorf("%s was routed to the Gemini native API", model)
		}
	}
}

// TestGeminiEndpointUsesTheNativeMethod covers the URL shape, including the alt=sse
// parameter that makes the response readable by the shared scanner.
func TestGeminiEndpointUsesTheNativeMethod(t *testing.T) {
	endpoint := geminiNativeEndpoint("gemini/gemini-3.8-flash", true)
	if !strings.Contains(endpoint, "gemini-3.8-flash:streamGenerateContent") {
		t.Errorf("the streaming method is missing from %q", endpoint)
	}
	if !strings.Contains(endpoint, "alt=sse") {
		t.Errorf("alt=sse is missing from %q; without it the response is a JSON array", endpoint)
	}
	if strings.Contains(endpoint, "gemini/") {
		t.Errorf("the registry prefix leaked into the URL: %q", endpoint)
	}
	// The non-streaming method must not claim to stream.
	if endpoint := geminiNativeEndpoint("gemini/gemini-3.8-flash", false); !strings.Contains(endpoint, ":generateContent") {
		t.Errorf("the non-streaming method is wrong: %q", endpoint)
	}
}

// TestGeminiPayloadUsesNativeFieldNames is the wire contract for the native shape.
func TestGeminiPayloadUsesNativeFieldNames(t *testing.T) {
	messages := []map[string]interface{}{
		{"role": "user", "content": "Analysiere."},
		{"role": "assistant", "content": "Antwort."},
	}
	tools := []map[string]interface{}{
		{"type": "function", "function": map[string]interface{}{
			"name":        "web_fetch",
			"description": "Ruft eine URL ab.",
			"parameters":  map[string]interface{}{"type": "object"},
		}},
	}
	body, err := buildGeminiPayload("gemini/gemini-3.8-flash", "SYSTEMVERTRAG", messages, tools,
		ChatRequest{ReasoningEffort: "high", MaxTokens: 4096}, nil)
	if err != nil {
		t.Fatalf("payload could not be built: %v", err)
	}

	var decoded map[string]interface{}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	// The system prompt is systemInstruction, not a message.
	if _, ok := decoded["systemInstruction"]; !ok {
		t.Error("systemInstruction is missing; the native API takes the system prompt there")
	}
	if _, wrong := decoded["messages"]; wrong {
		t.Error("the payload carries `messages`, which is the compatibility shape")
	}
	contents, ok := decoded["contents"].([]interface{})
	if !ok || len(contents) != 2 {
		t.Fatalf("contents is %v, want two entries (the system message must not be one)", decoded["contents"])
	}
	// The assistant role is named model on the native API.
	second, _ := contents[1].(map[string]interface{})
	if second["role"] != "model" {
		t.Errorf("the assistant role is %v, want model", second["role"])
	}
	// The thinking level lives under generationConfig.thinkingConfig.
	config, ok := decoded["generationConfig"].(map[string]interface{})
	if !ok {
		t.Fatal("generationConfig is missing")
	}
	thinking, ok := config["thinkingConfig"].(map[string]interface{})
	if !ok {
		t.Fatal("generationConfig.thinkingConfig is missing")
	}
	if thinking["thinkingLevel"] != "high" {
		t.Errorf("thinkingLevel is %v, want high", thinking["thinkingLevel"])
	}
	// Tools are functionDeclarations, not a nested function object.
	rawTools, ok := decoded["tools"].([]interface{})
	if !ok || len(rawTools) != 1 {
		t.Fatalf("tools is %v", decoded["tools"])
	}
	entry, _ := rawTools[0].(map[string]interface{})
	declarations, ok := entry["functionDeclarations"].([]interface{})
	if !ok || len(declarations) != 1 {
		t.Fatalf("functionDeclarations is %v", entry["functionDeclarations"])
	}
	first, _ := declarations[0].(map[string]interface{})
	if first["name"] != "web_fetch" {
		t.Errorf("the declaration name is wrong: %+v", first)
	}
}

// TestGeminiNeverReceivesMinimal covers the level the vendor rejects with an error.
func TestGeminiNeverReceivesMinimal(t *testing.T) {
	body, err := buildGeminiPayload("gemini/gemini-3.8-flash", "S",
		[]map[string]interface{}{{"role": "user", "content": "x"}}, nil,
		ChatRequest{ReasoningEffort: "minimal", MaxTokens: 1000}, nil)
	if err != nil {
		t.Fatalf("payload could not be built: %v", err)
	}
	if strings.Contains(string(body), "minimal") {
		t.Errorf("minimal was sent to Gemini, which rejects it:\n%s", body)
	}
}

// TestGeminiThoughtSignaturesRoundTrip is the reason this transport exists.
//
// The signature is captured from a response and must be returned with the next
// request. Losing it is not an error the API reports — it is a silent loss of the
// reasoning behind the model's own tool call.
func TestGeminiThoughtSignaturesRoundTrip(t *testing.T) {
	store := newGeminiSignatureStore(8)

	stream := strings.Join([]string{
		`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Ich habe nachgesehen.","thoughtSignature":"SIG-abc123"}]}}]}`,
		`data: {"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":10}}`,
	}, "\n")

	emitter, _ := newRecordingEmitter()
	if _, err := translateGeminiStream(strings.NewReader(stream), emitter, "m"); err != nil {
		// The translator uses the package store, so this call also exercises it.
		t.Fatalf("translation failed: %v", err)
	}
	if defaultGeminiSignatures.Lookup("Ich habe nachgesehen.") == "" {
		t.Fatal("the thought signature was not captured from the response")
	}

	// Now the follow-up request must carry it. A fresh store is used so the assertion
	// is about restoration, not about the package global.
	store.Store("Ich habe nachgesehen.", "SIG-abc123")
	body, err := buildGeminiPayload("gemini/gemini-3.8-flash", "S",
		[]map[string]interface{}{
			{"role": "user", "content": "Was steht dort?"},
			{"role": "assistant", "content": "Ich habe nachgesehen."},
		}, nil, ChatRequest{MaxTokens: 1000}, store)
	if err != nil {
		t.Fatalf("payload could not be built: %v", err)
	}
	if !strings.Contains(string(body), "SIG-abc123") {
		t.Errorf("the thought signature was not returned with the follow-up request:\n%s", body)
	}
}

// TestGeminiSignatureStoreIsBounded covers the denial-of-service vector: the store is
// fed by remote responses, so an unbounded one is a memory leak a server can drive.
func TestGeminiSignatureStoreIsBounded(t *testing.T) {
	store := newGeminiSignatureStore(4)
	for index := 0; index < 50; index++ {
		store.Store(string(rune('a'+index%26))+strings.Repeat("x", index+1), "sig")
	}
	if store.Len() > 4 {
		t.Errorf("the store holds %d entries, the ceiling was 4", store.Len())
	}
	// The most recent entry must survive eviction, because it belongs to the turn that
	// is about to be sent.
	store.Store("neuester", "sig-neu")
	if store.Lookup("neuester") == "" {
		t.Error("the most recent signature was evicted")
	}
}

// TestGeminiStreamAcceptsBothWireShapes covers the two response shapes. Supporting
// only one would make the transport depend on a query parameter staying honoured.
func TestGeminiStreamAcceptsBothWireShapes(t *testing.T) {
	sse := `data: {"candidates":[{"content":{"parts":[{"text":"A"}]}}]}` + "\n" +
		`data: {"candidates":[{"content":{"parts":[{"text":"B"}]}}]}`
	chunks, err := decodeGeminiStream(strings.NewReader(sse))
	if err != nil || len(chunks) != 2 {
		t.Fatalf("the event-stream shape produced %d chunks (err=%v)", len(chunks), err)
	}

	array := `[{"candidates":[{"content":{"parts":[{"text":"A"}]}}]},{"candidates":[{"content":{"parts":[{"text":"B"}]}}]}]`
	chunks, err = decodeGeminiStream(strings.NewReader(array))
	if err != nil || len(chunks) != 2 {
		t.Fatalf("the JSON-array shape produced %d chunks (err=%v)", len(chunks), err)
	}
}

// TestGeminiToolCallsGetStableIdentifiers covers a client requirement: the native API
// issues no call id, but the accumulator needs one to match a result to its call.
func TestGeminiToolCallsGetStableIdentifiers(t *testing.T) {
	first := geminiCallID("web_fetch", 0)
	second := geminiCallID("web_fetch", 0)
	if first != second {
		t.Errorf("the identifier is not stable: %q then %q", first, second)
	}
	if first == geminiCallID("web_fetch", 1) {
		t.Error("two calls in one turn share an identifier, so a result cannot be matched")
	}
	if strings.ContainsAny(first, " /:\"'") {
		t.Errorf("the identifier contains characters that would break the wire format: %q", first)
	}
}

// TestGeminiFunctionCallBecomesAClientDelta covers the translation of a native tool
// call into the delta the client accumulates.
func TestGeminiFunctionCallBecomesAClientDelta(t *testing.T) {
	stream := `data: {"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"web_fetch","args":{"url":"https://example.com"}}}]}}]}`
	emitter, recorder := newRecordingEmitter()
	calls, err := translateGeminiStream(strings.NewReader(stream), emitter, "m")
	if err != nil {
		t.Fatalf("translation failed: %v", err)
	}
	if len(calls) != 1 || calls[0].Name != "web_fetch" {
		t.Fatalf("the call was not assembled: %+v", calls)
	}
	if !strings.Contains(calls[0].Arguments, "https://example.com") {
		t.Errorf("the arguments were lost: %q", calls[0].Arguments)
	}
	joined := strings.Join(recorder.Events, "")
	if !strings.Contains(joined, "[[TOOL_DELTA]]") || !strings.Contains(joined, "[[TOOL_COMMIT]]") {
		t.Errorf("the call was not emitted on the client protocol:\n%s", joined)
	}
}

// TestGeminiThoughtPartsBecomeThinking covers the visibility split: a part marked as a
// thought is reasoning, not answer text.
func TestGeminiThoughtPartsBecomeThinking(t *testing.T) {
	stream := `data: {"candidates":[{"content":{"parts":[{"text":"Ich überlege.","thought":true},{"text":"Die Antwort."}]}}]}`
	emitter, recorder := newRecordingEmitter()
	if _, err := translateGeminiStream(strings.NewReader(stream), emitter, "m"); err != nil {
		t.Fatalf("translation failed: %v", err)
	}
	joined := strings.Join(recorder.Events, "")
	if !strings.Contains(joined, "[[THINKING]]:Ich überlege.") {
		t.Errorf("a thought part was not routed to the thinking channel:\n%s", joined)
	}
	if strings.Contains(joined, "data: Ich überlege.") {
		t.Errorf("a thought part leaked into the answer text:\n%s", joined)
	}
	if !strings.Contains(joined, "data: Die Antwort.") {
		t.Errorf("the answer text is missing:\n%s", joined)
	}
}

// TestEmitterEscapesNewlines keeps the answer from being truncated at the first
// paragraph break by the client's line-based event splitting.
func TestEmitterEscapesNewlines(t *testing.T) {
	var sink bytes.Buffer
	emitter := &streamEmitter{writer: &sink}
	emitter.Text("Absatz eins\n\nAbsatz zwei\r\n")
	emitted := sink.String()
	if strings.Contains(strings.TrimSuffix(emitted, "\n\n"), "\n\n\n") {
		t.Errorf("a raw newline survived into the data line:\n%q", emitted)
	}
	if !strings.Contains(emitted, "[VGT_NL]") {
		t.Errorf("newlines were not escaped:\n%q", emitted)
	}
	if strings.Contains(emitted, "\r") {
		t.Errorf("a carriage return survived:\n%q", emitted)
	}
}
