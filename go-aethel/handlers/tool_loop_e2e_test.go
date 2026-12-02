// STATUS: DIAMANT VGT SUPREME
package handlers

// THE CLIENT TOOL LOOP, END TO END
//
// Round 33 established that /v1/chat streams a tool call to the client rather than
// executing it. That means the loop the operator actually experiences has three steps,
// and until now none of them were tested together:
//
//	1. the operator sends a message        →  POST /v1/chat
//	2. the model asks for a tool           →  [[TOOL_DELTA]] in the stream
//	3. the client executes it              →  POST /v1/tools/execute
//	4. the client sends the result back    →  POST /v1/chat
//	5. the model concludes                 →  the answer the operator reads
//
// This is the shape of the operator's complaint that tools are not called properly or the
// task stops half-way. A break anywhere in the chain produces exactly that experience: a
// model that asks for something, and nothing that comes of it.
//
// The provider is the stub from the pipeline test; every call is local.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"go-aethel/security"
)

// postJSON drives one handler with a JSON body and returns the recorder.
func postJSON(t *testing.T, handler http.HandlerFunc, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	return recorder
}

// decodeToolStatus reads the status field every tool response carries.
func decodeToolStatus(t *testing.T, recorder *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var payload map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("the tool endpoint did not return JSON: %v\n%s", err, recorder.Body.String())
	}
	return payload
}

// TestTheClientToolLoopCompletes is the operator's whole experience, in order.
func TestTheClientToolLoopCompletes(t *testing.T) {
	var providerCalls int32
	server := chatStubServer(t, &providerCalls)
	_, weather, _ := chatE2EState(t, server)

	// 1. The operator asks.
	first, err := json.Marshal(map[string]interface{}{
		"model_id":  "deepseek/deepseek-flash",
		"use_tools": true,
		"messages":  []map[string]string{{"role": "user", "content": "Wie warm ist es in Koeln?"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	chatOne := postJSON(t, handleChat, "/v1/chat", string(first))
	if !strings.Contains(chatOne.Body.String(), "[[TOOL_DELTA]]") {
		t.Fatalf("the model's tool call never reached the client, so the loop cannot start:\n%s",
			chatOne.Body.String())
	}

	// 2. The client executes exactly the tool the stream named.
	execute := postJSON(t, handleToolExecute, "/v1/tools/execute",
		`{"name":"weather_lookup","args":{"city":"Koeln"}}`)
	status := decodeToolStatus(t, execute)
	// A read-only tool must not be gated; if it is, this test is measuring the wrong thing.
	if got, _ := status["status"].(string); got != "success" {
		t.Fatalf("executing a read-only tool returned %q: %s", got, execute.Body.String())
	}
	if ran := atomic.LoadInt32(&weather.calls); ran != 1 {
		t.Fatalf("the tool endpoint ran the tool %d times, want exactly 1", ran)
	}
	result, _ := status["result"].(string)
	if strings.TrimSpace(result) == "" {
		t.Fatalf("the tool returned no result for the client to send back: %s", execute.Body.String())
	}

	// 3. The client sends the result back, in the shape a provider expects.
	second, err := json.Marshal(map[string]interface{}{
		"model_id":  "deepseek/deepseek-flash",
		"use_tools": true,
		"messages": []map[string]interface{}{
			{"role": "user", "content": "Wie warm ist es in Koeln?"},
			{
				"role":    "assistant",
				"content": "",
				"tool_calls": []map[string]interface{}{{
					"id": "call_1", "type": "function",
					"function": map[string]string{"name": "weather_lookup", "arguments": `{"city":"Koeln"}`},
				}},
			},
			{"role": "tool", "tool_call_id": "call_1", "content": result},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	chatTwo := postJSON(t, handleChat, "/v1/chat", string(second))
	if chatTwo.Code != http.StatusOK {
		t.Fatalf("the follow-up turn returned %d: %s", chatTwo.Code, chatTwo.Body.String())
	}
	if !strings.Contains(chatTwo.Body.String(), "In Koeln sind es 21 Grad") {
		t.Fatalf("the model's conclusion never reached the operator:\n%s", chatTwo.Body.String())
	}
	// Two provider calls: the question, then the conclusion after the tool result.
	if made := atomic.LoadInt32(&providerCalls); made != 2 {
		t.Fatalf("the provider was called %d times, want 2 for a completed tool loop", made)
	}
	t.Logf("tool loop: %d provider calls, %d tool executions", providerCalls, weather.calls)
}

// TestTheToolEndpointGatesAModerateToolAndConsumesTheToken covers the approval path of the
// same endpoint: the operator is asked, and the grant works exactly once.
func TestTheToolEndpointGatesAModerateToolAndConsumesTheToken(t *testing.T) {
	var providerCalls int32
	server := chatStubServer(t, &providerCalls)
	app, _, browser := chatE2EState(t, server)
	// The approval gate needs the manager the application wires at boot.
	app.approvals = security.NewApprovalManager(filepath.Join(t.TempDir(), "approvals.json"))

	request := `{"name":"web_browser","args":{"url":"https://example.invalid/"}}`
	first := postJSON(t, handleToolExecute, "/v1/tools/execute", request)
	payload := decodeToolStatus(t, first)
	if got, _ := payload["status"].(string); got != "security_intervention" {
		t.Fatalf("a moderate tool returned %q instead of asking for approval: %s", got, first.Body.String())
	}
	token, _ := payload["approval_token"].(string)
	if strings.TrimSpace(token) == "" {
		t.Fatalf("the gate asked for approval without issuing a token, so the operator cannot comply: %s",
			first.Body.String())
	}

	// The operator approves by resending with the token.
	approved := postJSON(t, handleToolExecute, "/v1/tools/execute",
		fmt.Sprintf(`{"name":"web_browser","args":{"url":"https://example.invalid/"},"approval_token":%q}`, token))
	approvedPayload := decodeToolStatus(t, approved)
	if got, _ := approvedPayload["status"].(string); got == "security_intervention" {
		t.Fatalf("the token was not accepted: %s", approved.Body.String())
	}

	// The tool itself must have run exactly once across the gate and the approval.
	if ran := atomic.LoadInt32(&browser.calls); ran != 1 {
		t.Fatalf("the gated tool ran %d times, want exactly 1 after one approval", ran)
	}

	// And it must not work twice: a one-time grant is one time.
	replayed := postJSON(t, handleToolExecute, "/v1/tools/execute",
		fmt.Sprintf(`{"name":"web_browser","args":{"url":"https://example.invalid/"},"approval_token":%q}`, token))
	replayPayload := decodeToolStatus(t, replayed)
	if got, _ := replayPayload["status"].(string); got != "security_intervention" && got != "security_blocked" {
		t.Fatalf("a consumed approval token was accepted again (status %q): %s", got, replayed.Body.String())
	}
}

// TestTheToolEndpointRefusesWhatItCannotExecute keeps the endpoint's own boundary.
func TestTheToolEndpointRefusesWhatItCannotExecute(t *testing.T) {
	var providerCalls int32
	server := chatStubServer(t, &providerCalls)
	_, weather, _ := chatE2EState(t, server)

	cases := map[string]string{
		"unknown tool":      `{"name":"does_not_exist","args":{"x":1}}`,
		"empty name":        `{"name":"","args":{"x":1}}`,
		"no arguments":      `{"name":"weather_lookup"}`,
		"invalid json":      `{"name":"weather_lookup","args":`,
		"unknown field":     `{"name":"weather_lookup","args":{"city":"Koeln"},"extra":true}`,
		"arguments as text": `{"name":"weather_lookup","args":"not-an-object"}`,
	}
	for name, body := range cases {
		recorder := postJSON(t, handleToolExecute, "/v1/tools/execute", body)
		payload := decodeToolStatus(t, recorder)
		if got, _ := payload["status"].(string); got == "success" {
			t.Errorf("%s was executed: %s", name, recorder.Body.String())
		}
	}
	if ran := atomic.LoadInt32(&weather.calls); ran != 0 {
		t.Fatalf("a refused request executed the tool %d time(s)", ran)
	}

	// The method contract.
	getRequest := httptest.NewRequest(http.MethodGet, "/v1/tools/execute", nil)
	getRecorder := httptest.NewRecorder()
	handleToolExecute(getRecorder, getRequest)
	if getRecorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET on the tool endpoint returned %d, want 405", getRecorder.Code)
	}
}
