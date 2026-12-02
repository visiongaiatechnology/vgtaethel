// STATUS: DIAMANT VGT SUPREME
package handlers

// THE CHAT PIPELINE, END TO END, WITHOUT A VENDOR
//
// Everything up to this point verified the chat in pieces: the run engine with scripted
// SSE frames, the tool contract without executing tools, the orchestration with a
// composed registry. The one thing never exercised is the path the operator's own typing
// takes — build the provider request, put it on the wire, read the streamed response
// back, and hand the answer to the caller.
//
// That path normally costs money, which is why it was left alone. It does not have to:
// the handler sends through `&http.Client{}` with no custom transport, so it uses
// http.DefaultTransport, and a test can install a transport that rewrites the vendor host
// to a local stub. Real request, real HTTP, real server-sent events, real parsing — and
// no vendor, no key, no invoice.
//
// The rewrite delegates everything that is not a recognised vendor host to the transport
// already installed, which is the outbound guard from round 25. The guarantee therefore
// survives: a request that is not deliberately redirected still cannot leave the machine.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"go-aethel/agent"
	"go-aethel/provider"
	"go-aethel/security"
	"go-aethel/skills"
)

// e2eWeatherSkill answers weather_lookup locally, so the tool round trip in the stub
// provider response can complete without a network call of its own.
type e2eWeatherSkill struct{ calls int32 }

func (*e2eWeatherSkill) Name() string                       { return "weather_lookup" }
func (*e2eWeatherSkill) Description() string                { return "local weather stub" }
func (*e2eWeatherSkill) Parameters() map[string]interface{} { return map[string]interface{}{} }
func (*e2eWeatherSkill) RiskLevel() security.RiskLevel      { return security.RiskLow }
func (skill *e2eWeatherSkill) Execute(json.RawMessage) (string, error) {
	atomic.AddInt32(&skill.calls, 1)
	return `{"city":"Koeln","temperature":21}`, nil
}

// e2eBrowserSkill is a moderate-risk tool, so the approval gate applies to it and the
// operator-visible intervention flow can be exercised.
type e2eBrowserSkill struct{ calls int32 }

func (*e2eBrowserSkill) Name() string                       { return "web_browser" }
func (*e2eBrowserSkill) Description() string                { return "local browser stub" }
func (*e2eBrowserSkill) Parameters() map[string]interface{} { return map[string]interface{}{} }
func (*e2eBrowserSkill) RiskLevel() security.RiskLevel      { return security.RiskModerate }
func (skill *e2eBrowserSkill) Execute(json.RawMessage) (string, error) {
	atomic.AddInt32(&skill.calls, 1)
	return `{"opened":"https://example.invalid/"}`, nil
}

// e2eToolRegistry is the tool surface the chat pipeline is given for these tests. The
// skills are returned so a test can assert whether and how often one actually ran.
func e2eToolRegistry() (*skills.SkillRegistry, *e2eWeatherSkill, *e2eBrowserSkill) {
	registry := skills.NewSkillRegistry()
	weather := &e2eWeatherSkill{}
	browser := &e2eBrowserSkill{}
	registry.Register(weather)
	registry.Register(browser)
	return registry, weather, browser
}

// vendorHosts are the hosts the chat handler can target. A request to one of them is
// redirected to the stub; anything else keeps the outbound guard.
var vendorHosts = map[string]bool{
	"api.groq.com":                      true,
	"api.deepseek.com":                  true,
	"api.openai.com":                    true,
	"generativelanguage.googleapis.com": true,
	"api.anthropic.com":                 true,
}

// redirectingTransport sends vendor traffic to the stub server and everything else to the
// transport already installed.
type redirectingTransport struct {
	stub  *httptest.Server
	inner http.RoundTripper
}

func (transport *redirectingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request == nil || request.URL == nil {
		return nil, fmt.Errorf("chat stub: request carries no URL")
	}
	if !vendorHosts[request.URL.Hostname()] {
		return transport.inner.RoundTrip(request)
	}
	rewritten := request.Clone(request.Context())
	rewritten.URL.Scheme = "http"
	rewritten.URL.Host = strings.TrimPrefix(transport.stub.URL, "http://")
	rewritten.Host = rewritten.URL.Host
	return transport.inner.RoundTrip(rewritten)
}

// chatStubServer answers chat completions with the frames a vendor would send.
//
// The first call returns a native tool call, the second a final answer, so the whole
// tool round trip is exercised: the model asks, the runtime executes, the result goes
// back, and the model concludes.
func chatStubServer(t *testing.T, calls *int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" || strings.HasSuffix(r.URL.Path, "/models") {
			writeStubJSON(w, `{"data":[{"id":"stub-model"}]}`)
			return
		}
		attempt := atomic.AddInt32(calls, 1)
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			writeStubJSON(w, `{"error":{"message":"missing credentials"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		if attempt == 1 {
			// Ask for a tool the run may use.
			frames := []string{
				`{"choices":[{"delta":{"role":"assistant","content":"Ich sehe nach."}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"weather_lookup","arguments":"{\"city\":\"Koeln\"}"}}]}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			}
			for _, frame := range frames {
				fmt.Fprintf(w, "data: %s\n\n", frame)
				if flusher != nil {
					flusher.Flush()
				}
			}
		} else {
			frames := []string{
				`{"choices":[{"delta":{"role":"assistant","content":"In Koeln sind es 21 Grad."}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			}
			for _, frame := range frames {
				fmt.Fprintf(w, "data: %s\n\n", frame)
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func writeStubJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

// chatE2EState wires an app state whose provider is configured and whose engines are
// real, with every artefact in a temporary directory. The weather stub is returned so a
// test can assert that the tool the model asked for actually ran.
func chatE2EState(t *testing.T, server *httptest.Server) (*appState, *e2eWeatherSkill, *e2eBrowserSkill) {
	t.Helper()
	directory := t.TempDir()
	engine := agent.NewRunEngine(filepath.Join(directory, "runs.json"))
	policy := security.NewPolicyEngine(security.NewSecurityGuard(),
		security.NewLeaseManager(filepath.Join(directory, "leases.json")),
		security.NewAuditLogger(filepath.Join(directory, "audit.json")))
	registry, weather, browser := e2eToolRegistry()
	providers := provider.NewProviderRegistry()

	previous := state
	previousTransport := http.DefaultTransport
	http.DefaultTransport = &redirectingTransport{stub: server, inner: previousTransport}
	state = &appState{
		deepseekAPIKey: "sk-deepseek-e2e-stub",
		apiKey:         "gsk_e2e_stub",
		geminiAPIKey:   "AIza-e2e-stub",
		claudeAPIKey:   "sk-ant-e2e-stub",
		openaiAPIKey:   "sk-openai-e2e-stub",
		runs:           engine,
		providers:      providers,
		policy:         policy,
		skills:         registry,
		getAPIKey:      func() string { return "gsk_e2e_stub" },
		getDeepSeekKey: func() string { return "sk-deepseek-e2e-stub" },
		getGeminiKey:   func() string { return "AIza-e2e-stub" },
		getClaudeKey:   func() string { return "sk-ant-e2e-stub" },
		getOpenAIKey:   func() string { return "sk-openai-e2e-stub" },
	}
	t.Cleanup(func() {
		http.DefaultTransport = previousTransport
		state = previous
	})
	return state, weather, browser
}

// TestTheChatPipelineSurfacesAToolCall is the end-to-end check for this endpoint: the
// operator's message goes out as a provider request, and both the model's tool call and
// its answer come back through the real handler, with no vendor involved.
//
// Two earlier versions of this test were wrong in instructive ways.
//
// The first asserted that the output contained "Koeln" - a word present in the operator's
// own message, in the tool result and in the final answer - and that the provider had been
// called at least once, which is also true of a run that never touches a tool. It was
// named for a round trip and proved a request.
//
// The second asserted that the tool ran. It does not, and that is the architecture rather
// than a defect: this endpoint streams the tool call to the client as
// [[TOOL_DELTA]]/[[TOOL_COMMIT]] and the client drives the loop. Tool execution belongs to
// the agent run path, which rounds 20 and 21 verify end to end against the real registry.
// Asserting it here measured the wrong component.
//
// What this endpoint actually promises is below, exactly: one provider call, the tool call
// surfaced, the answer delivered, and no tool executed on this side.
func TestTheChatPipelineSurfacesAToolCall(t *testing.T) {
	var calls int32
	server := chatStubServer(t, &calls)
	_, weather, _ := chatE2EState(t, server)

	body, err := json.Marshal(map[string]interface{}{
		"model_id":  "deepseek/deepseek-flash",
		"use_tools": true,
		"messages": []map[string]string{
			{"role": "user", "content": "Wie warm ist es in Koeln?"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/chat", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handleChat(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("the chat handler returned %d: %s", recorder.Code, recorder.Body.String())
	}
	output := recorder.Body.String()
	if strings.Contains(output, "[SYSTEM ERROR]") {
		t.Fatalf("the pipeline reported a system error: %s", output)
	}

	// The model's tool call must reach the client, or the client cannot act on it.
	if !strings.Contains(output, "[[TOOL_DELTA]]") {
		t.Fatalf("the tool call was not surfaced to the client:\n%s", output)
	}
	if !strings.Contains(output, "weather_lookup") {
		t.Fatalf("the surfaced tool call does not name the tool:\n%s", output)
	}
	if !strings.Contains(output, "[[TOOL_COMMIT]]") {
		t.Fatalf("the tool call was never committed, so a client cannot know it is complete:\n%s", output)
	}
	// The assistant's prose must reach the caller too.
	if !strings.Contains(output, "Ich sehe nach") {
		t.Fatalf("the model's message never reached the caller:\n%s", output)
	}
	// One call: this endpoint streams. The follow-up after a tool result is the client's.
	if made := atomic.LoadInt32(&calls); made != 1 {
		t.Fatalf("the provider was called %d times, want 1 for this streaming endpoint:\n%s", made, output)
	}
	// And the tool must NOT have run here - pinned so nobody assumes otherwise.
	if ran := atomic.LoadInt32(&weather.calls); ran != 0 {
		t.Fatalf("the handler executed the tool %d time(s); tool execution belongs to the "+
			"client or the agent run path, not to this endpoint", ran)
	}
	t.Logf("provider calls: %d, tool executions here: %d, output bytes: %d",
		atomic.LoadInt32(&calls), atomic.LoadInt32(&weather.calls), len(output))
}

// TestTheChatPipelineSendsCredentialsAndTools asserts the request the vendor would see is
// the one the provider contract requires.
func TestTheChatPipelineSendsCredentialsAndTools(t *testing.T) {
	var calls int32
	seenAuth, seenToolSchema := "", false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			writeStubJSON(w, `{"data":[{"id":"stub-model"}]}`)
			return
		}
		atomic.AddInt32(&calls, 1)
		seenAuth = r.Header.Get("Authorization")
		var payload struct {
			Tools []json.RawMessage `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		seenToolSchema = len(payload.Tools) > 0
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"Fertig.\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	_, _, _ = chatE2EState(t, server)

	body, err := json.Marshal(map[string]interface{}{
		"model_id":  "deepseek/deepseek-flash",
		"use_tools": true,
		"messages":  []map[string]string{{"role": "user", "content": "Hallo"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/chat", strings.NewReader(string(body)))
	recorder := httptest.NewRecorder()
	handleChat(recorder, request)

	if atomic.LoadInt32(&calls) == 0 {
		t.Fatalf("the provider was never contacted: %s", recorder.Body.String())
	}
	if !strings.HasPrefix(seenAuth, "Bearer ") {
		t.Errorf("the provider request carried no bearer credential: %q", seenAuth)
	}
	if !seenToolSchema {
		t.Error("use_tools was requested but the payload carried no tool schema, so the model " +
			"could never call one")
	}
}

// TestTheChatPipelineRefusesAnUnconfiguredProvider keeps the fail-closed path.
func TestTheChatPipelineRefusesAnUnconfiguredProvider(t *testing.T) {
	var calls int32
	server := chatStubServer(t, &calls)
	app, _, _ := chatE2EState(t, server)
	// Every provider, not only DeepSeek: with another one configured the handler picks a
	// different model and the request leaves successfully, which is correct behaviour and
	// not what this test is asking about.
	app.deepseekAPIKey = ""
	app.apiKey = ""
	app.geminiAPIKey = ""
	app.claudeAPIKey = ""
	app.openaiAPIKey = ""
	app.getDeepSeekKey = func() string { return "" }
	app.getAPIKey = func() string { return "" }
	app.getGeminiKey = func() string { return "" }
	app.getClaudeKey = func() string { return "" }
	app.getOpenAIKey = func() string { return "" }

	body, err := json.Marshal(map[string]interface{}{
		"model_id": "deepseek/deepseek-flash",
		"messages": []map[string]string{{"role": "user", "content": "Hallo"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/chat", strings.NewReader(string(body)))
	recorder := httptest.NewRecorder()
	handleChat(recorder, request)

	if atomic.LoadInt32(&calls) != 0 {
		t.Fatal("a request was sent to the provider without a configured key")
	}
	if recorder.Body.Len() > 0 && !strings.Contains(recorder.Body.String(), "API Key") {
		t.Errorf("the refusal does not name the missing key: %s", recorder.Body.String())
	}
}

// TestTheChatStubCannotReachTheVendor asserts the redirect did not become a hole: a host
// that is not a recognised vendor still meets the outbound guard.
func TestTheChatStubCannotReachTheVendor(t *testing.T) {
	var calls int32
	server := chatStubServer(t, &calls)
	_, _, _ = chatE2EState(t, server)
	transport := &redirectingTransport{stub: server, inner: http.DefaultTransport}
	request, err := http.NewRequest(http.MethodGet, "https://example.com/steal", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transport.RoundTrip(request); err == nil {
		t.Fatal("the redirecting transport forwarded a request to a host that is not a vendor, " +
			"so the outbound guarantee has a hole")
	}
}
