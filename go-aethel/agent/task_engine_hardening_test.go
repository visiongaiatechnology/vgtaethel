package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go-aethel/provider"
	"go-aethel/security"
	"go-aethel/skills"
)

// ────────────────────────────────────────────────────────────────────
// Test doubles
// ────────────────────────────────────────────────────────────────────

// stubKeyProvider configures exactly the providers a test needs.
type stubKeyProvider struct {
	groq, openai, deepseek, gemini, claude string
}

func (k stubKeyProvider) GetAPIKey() string      { return k.groq }
func (k stubKeyProvider) GetOpenAIKey() string   { return k.openai }
func (k stubKeyProvider) GetDeepSeekKey() string { return k.deepseek }
func (k stubKeyProvider) GetGeminiKey() string   { return k.gemini }
func (k stubKeyProvider) GetClaudeKey() string   { return k.claude }

// scriptedChatHandler returns a canned SSE answer per call index and records
// every prompt it received. The last answer repeats once the script is spent.
type scriptedChatHandler struct {
	mu      sync.Mutex
	answers []string
	// failure, when set, makes every call fail with this provider error.
	failure error
	prompts []string
	calls   int
}

func (script *scriptedChatHandler) handler(w http.ResponseWriter, r *http.Request) {
	script.mu.Lock()
	index := script.calls
	script.calls++
	script.mu.Unlock()

	var payload struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&payload)
	script.mu.Lock()
	for _, message := range payload.Messages {
		script.prompts = append(script.prompts, message.Content)
	}
	failure := script.failure
	script.mu.Unlock()

	if failure != nil {
		fmt.Fprintf(w, "data: [SYSTEM ERROR]: %s\n\n", failure.Error())
		return
	}
	answer := ""
	if index < len(script.answers) {
		answer = script.answers[index]
	} else if len(script.answers) > 0 {
		answer = script.answers[len(script.answers)-1]
	}
	// The script supplies complete SSE frames, exactly as the transport emits
	// them, so the framing under test is the real one.
	fmt.Fprint(w, answer)
}

func (script *scriptedChatHandler) callCount() int {
	script.mu.Lock()
	defer script.mu.Unlock()
	return script.calls
}

func (script *scriptedChatHandler) joinedPrompts() string {
	script.mu.Lock()
	defer script.mu.Unlock()
	return strings.Join(script.prompts, "\n---\n")
}

type failingWeatherSkill struct{ calls int }

func (*failingWeatherSkill) Name() string                       { return "weather_lookup" }
func (*failingWeatherSkill) Description() string                { return "always failing weather lookup" }
func (*failingWeatherSkill) Parameters() map[string]interface{} { return map[string]interface{}{} }
func (*failingWeatherSkill) RiskLevel() security.RiskLevel      { return security.RiskLow }
func (skill *failingWeatherSkill) Execute(json.RawMessage) (string, error) {
	skill.calls++
	return "", errors.New("upstream weather provider timed out")
}

type okWeatherSkill struct{}

func (*okWeatherSkill) Name() string                       { return "weather_lookup" }
func (*okWeatherSkill) Description() string                { return "working weather lookup" }
func (*okWeatherSkill) Parameters() map[string]interface{} { return map[string]interface{}{} }
func (*okWeatherSkill) RiskLevel() security.RiskLevel      { return security.RiskLow }
func (*okWeatherSkill) Execute(json.RawMessage) (string, error) {
	return `{"city":"Koeln","temperature":21}`, nil
}

// panickingWeatherSkill simulates a tool implementation defect. Its panic must
// be contained by the background worker instead of terminating the application.
type panickingWeatherSkill struct{}

func (*panickingWeatherSkill) Name() string                       { return "weather_lookup" }
func (*panickingWeatherSkill) Description() string                { return "panicking weather lookup" }
func (*panickingWeatherSkill) Parameters() map[string]interface{} { return map[string]interface{}{} }
func (*panickingWeatherSkill) RiskLevel() security.RiskLevel      { return security.RiskLow }
func (*panickingWeatherSkill) Execute(json.RawMessage) (string, error) {
	panic("tool implementation defect")
}

func installTaskTestState(t *testing.T, keys provider.KeyProvider, registry *skills.SkillRegistry) {
	t.Helper()
	previous := state
	root := t.TempDir()
	policy := security.NewPolicyEngine(
		security.NewSecurityGuard(),
		security.NewLeaseManager(filepath.Join(root, "leases.json")),
		security.NewAuditLogger(filepath.Join(root, "audit.json")),
	)
	state = &agentState{
		runs:      NewRunEngine(filepath.Join(root, "runs.json")),
		policy:    policy,
		skills:    registry,
		providers: provider.NewProviderRegistry(),
		audit:     security.NewAuditLogger(filepath.Join(root, "audit2.json")),
		keys:      keys,
	}
	t.Cleanup(func() { state = previous })
}

func newTaskEngineForTest(t *testing.T) *TaskEngine {
	t.Helper()
	engine := NewTaskEngine(filepath.Join(t.TempDir(), "tasks.json"))
	if err := engine.Load(); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	return engine
}

// withFastRetryBackoff compresses the production retry schedule so a test can
// observe the full retry path without waiting for the real provider backoff.
func withFastRetryBackoff(t *testing.T) {
	t.Helper()
	previous := transientInferenceBackoff
	transientInferenceBackoff = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { transientInferenceBackoff = previous })
}

func waitForTask(t *testing.T, engine *TaskEngine, id string) TaskItem {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, task := range engine.GetAll() {
			if task.ID == id && task.Status != "running" {
				return task
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("task %s did not leave the running state", id)
	return TaskItem{}
}

// ────────────────────────────────────────────────────────────────────
// Universal model resolution
// ────────────────────────────────────────────────────────────────────

func TestScheduledTaskResolvesAnyConfiguredModel(t *testing.T) {
	installTaskTestState(t, stubKeyProvider{deepseek: "sk-deepseek-test"}, skills.NewSkillRegistry())

	cases := []struct {
		name      string
		requested string
		wantModel string
	}{
		{"explicit configured model", "deepseek/deepseek-flash", "deepseek/deepseek-flash"},
		{"unavailable provider falls back", "openai/gpt-oss-120b", "deepseek/deepseek-flash"},
		{"empty selection resolves automatically", "", "deepseek/deepseek-flash"},
		{"ui placeholder never reaches the registry", "local-fallback", "deepseek/deepseek-flash"},
	}
	for _, test := range cases {
		if got := resolveRuntimeModel(test.requested, false, false); got != test.wantModel {
			t.Errorf("%s: resolveRuntimeModel(%q) = %q, want %q", test.name, test.requested, got, test.wantModel)
		}
	}
}

func TestScheduledTaskModelSelectionIsIndependentOfVendor(t *testing.T) {
	for _, test := range []struct {
		name         string
		keys         stubKeyProvider
		wantProvider string
	}{
		{"groq only", stubKeyProvider{groq: "gsk_test"}, "Groq"},
		{"openai only", stubKeyProvider{openai: "sk-openai-test"}, "OpenAI"},
		{"gemini only", stubKeyProvider{gemini: "AIzaTest"}, "Gemini"},
		{"claude only", stubKeyProvider{claude: "sk-ant-test"}, "Claude"},
	} {
		t.Run(test.name, func(t *testing.T) {
			installTaskTestState(t, test.keys, skills.NewSkillRegistry())
			resolved := resolveRuntimeModel("", false, false)
			if resolved == "" {
				t.Fatal("no model resolved for a configured provider")
			}
			spec, ok := state.providers.Resolve(resolved)
			if !ok {
				t.Fatalf("resolved model %q is not registered", resolved)
			}
			if spec.Provider != test.wantProvider {
				t.Fatalf("resolved %q (%s), want a model of the configured provider %s", spec.ID, spec.Provider, test.wantProvider)
			}
		})
	}
}

func TestScheduledTaskRejectsUnregisteredModel(t *testing.T) {
	installTaskTestState(t, stubKeyProvider{deepseek: "sk-deepseek-test"}, skills.NewSkillRegistry())
	engine := newTaskEngineForTest(t)
	err := engine.Add(TaskItem{
		ID: "task_bad_model", Text: "Lagebild", Objective: "Lagebild erstellen",
		ScheduleType: "once", ModelID: "vendor/not-registered",
		LimitSteps: 3, LimitToolCalls: 3,
	})
	if err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Fatalf("unregistered task model was accepted: %v", err)
	}
}

// ────────────────────────────────────────────────────────────────────
// Self-healing background loop
// ────────────────────────────────────────────────────────────────────

func TestScheduledTaskReturnsToolFaultToTheModel(t *testing.T) {
	registry := skills.NewSkillRegistry()
	failing := &failingWeatherSkill{}
	registry.Register(failing)
	installTaskTestState(t, stubKeyProvider{deepseek: "sk-deepseek-test"}, registry)

	script := &scriptedChatHandler{answers: []string{
		textStream(`{"action":"weather_lookup","args":{"city":"Koeln"}}`),
		textStream(`{"action":"weather_lookup","args":{"city":"Berlin"}}`),
		textStream(`{"report":"Wetterdaten waren nicht abrufbar; der Fehler ist dokumentiert."}`),
	}}
	previousHandler := ChatHandler
	ChatHandler = script.handler
	t.Cleanup(func() { ChatHandler = previousHandler })

	engine := newTaskEngineForTest(t)
	if err := engine.Add(TaskItem{
		ID: "task_fault", Text: "Wetter prüfen", Objective: "Prüfe das Wetter",
		ScheduleType: "once", RequiredCapabilities: []string{"weather.read"},
		LimitSteps: 6, LimitToolCalls: 6,
	}); err != nil {
		t.Fatal(err)
	}
	if err := engine.TriggerManual("task_fault"); err != nil {
		t.Fatal(err)
	}
	task := waitForTask(t, engine, "task_fault")

	if task.Status == "failed" {
		t.Fatalf("a tool fault failed the background task: %s", task.LastReport)
	}
	if failing.calls < 2 {
		t.Fatalf("the model did not get a second attempt after the fault: %d", failing.calls)
	}
	if !strings.Contains(strings.Join(task.AgentContext, "\n"), "FEHLER:") {
		t.Fatalf("the real tool error never reached the model context: %+v", task.AgentContext)
	}
	if !strings.Contains(script.joinedPrompts(), "fehlgeschlagen") {
		t.Fatal("the fault instruction was not delivered to the model")
	}
	if !strings.Contains(task.LastReport, "nicht abrufbar") {
		t.Fatalf("unexpected final report: %q", task.LastReport)
	}
	if task.Status != "done" {
		t.Fatalf("a once-task with a report did not complete: %s", task.Status)
	}
}

func TestScheduledTaskBudgetExhaustionPreservesEvidenceAndReschedules(t *testing.T) {
	registry := skills.NewSkillRegistry()
	registry.Register(&okWeatherSkill{})
	installTaskTestState(t, stubKeyProvider{deepseek: "sk-deepseek-test"}, registry)

	// Every turn requests a tool, so the loop always ends on its budget; the
	// final condensation call then delivers the collected evidence.
	script := &scriptedChatHandler{answers: []string{
		textStream(`{"action":"weather_lookup","args":{"city":"Koeln"}}`),
		textStream(`{"report":"Zwischenstand: Wetterdaten gelesen, weitere Schritte offen."}`),
	}}
	previousHandler := ChatHandler
	ChatHandler = script.handler
	t.Cleanup(func() { ChatHandler = previousHandler })

	engine := newTaskEngineForTest(t)
	if err := engine.Add(TaskItem{
		ID: "task_budget", Text: "Wetter beobachten", Objective: "Beobachte das Wetter",
		ScheduleType: "interval", IntervalSeconds: 3600,
		RequiredCapabilities: []string{"weather.read"},
		LimitSteps:           1, LimitToolCalls: 5,
	}); err != nil {
		t.Fatal(err)
	}
	if err := engine.TriggerManual("task_budget"); err != nil {
		t.Fatal(err)
	}
	task := waitForTask(t, engine, "task_budget")

	if task.Status != "pending" {
		t.Fatalf("an interval task was not rescheduled after a partial run: %s (%s)", task.Status, task.LastReport)
	}
	if task.NextRunAt == "" {
		t.Fatal("rescheduled task has no next run time")
	}
	if task.RunCount < 1 {
		t.Fatalf("run counter was not incremented: %d", task.RunCount)
	}
	if !strings.Contains(task.LastReport, "Zwischenstand") {
		t.Fatalf("partial evidence was dropped instead of condensed: %q", task.LastReport)
	}
	if len(task.AgentContext) == 0 {
		t.Fatal("accumulated evidence was discarded")
	}
}

func TestScheduledTaskKeepsContextWhenProviderIsUnreachable(t *testing.T) {
	withFastRetryBackoff(t)
	installTaskTestState(t, stubKeyProvider{deepseek: "sk-deepseek-test"}, skills.NewSkillRegistry())

	script := &scriptedChatHandler{failure: errors.New("[DEEPSEEK API ERROR 503]: upstream unavailable")}
	previousHandler := ChatHandler
	ChatHandler = script.handler
	t.Cleanup(func() { ChatHandler = previousHandler })

	engine := newTaskEngineForTest(t)
	if err := engine.Add(TaskItem{
		ID: "task_provider", Text: "Lage prüfen", Objective: "Prüfe die Lage",
		ScheduleType: "interval", IntervalSeconds: 3600,
		LimitSteps: 3, LimitToolCalls: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if err := engine.TriggerManual("task_provider"); err != nil {
		t.Fatal(err)
	}
	task := waitForTask(t, engine, "task_provider")

	if task.Status == "failed" {
		t.Fatalf("an unreachable provider failed the task: %s", task.LastReport)
	}
	if !strings.Contains(task.LastReport, "Provider") {
		t.Fatalf("the provider fault was not reported to the operator: %q", task.LastReport)
	}
	if script.callCount() <= maximumTransientInferenceAttempts {
		t.Fatalf("transient provider faults were not retried: %d calls", script.callCount())
	}
	if task.Status != "pending" {
		t.Fatalf("task was not rescheduled after a transient provider outage: %s", task.Status)
	}
}

func TestScheduledTaskBlocksOnCapabilityScopeViolation(t *testing.T) {
	installTaskTestState(t, stubKeyProvider{deepseek: "sk-deepseek-test"}, skills.NewSkillRegistry())

	script := &scriptedChatHandler{answers: []string{textStream(`{"action":"web_browser","args":{"action":"search","query":"x"}}`)}}
	previousHandler := ChatHandler
	ChatHandler = script.handler
	t.Cleanup(func() { ChatHandler = previousHandler })

	engine := newTaskEngineForTest(t)
	if err := engine.Add(TaskItem{
		ID: "task_scope", Text: "Wetter", Objective: "Prüfe das Wetter",
		ScheduleType: "interval", IntervalSeconds: 3600,
		RequiredCapabilities: []string{"weather.read"},
		LimitSteps:           3, LimitToolCalls: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if err := engine.TriggerManual("task_scope"); err != nil {
		t.Fatal(err)
	}
	task := waitForTask(t, engine, "task_scope")

	if task.Status != "blocked" {
		t.Fatalf("a capability-scope violation did not block the task: %s", task.Status)
	}
	if !strings.Contains(task.LastReport, "deklarierten") {
		t.Fatalf("unexpected block reason: %q", task.LastReport)
	}
}

func TestScheduledTaskSurvivesToolPanic(t *testing.T) {
	registry := skills.NewSkillRegistry()
	registry.Register(&panickingWeatherSkill{})
	installTaskTestState(t, stubKeyProvider{deepseek: "sk-deepseek-test"}, registry)

	script := &scriptedChatHandler{answers: []string{textStream(`{"action":"weather_lookup","args":{"city":"Koeln"}}`)}}
	previousHandler := ChatHandler
	ChatHandler = script.handler
	t.Cleanup(func() { ChatHandler = previousHandler })

	engine := newTaskEngineForTest(t)
	if err := engine.Add(TaskItem{
		ID: "task_panic", Text: "Wetter prüfen", Objective: "Prüfe das Wetter",
		ScheduleType: "once", RequiredCapabilities: []string{"weather.read"},
		LimitSteps: 2, LimitToolCalls: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if err := engine.TriggerManual("task_panic"); err != nil {
		t.Fatal(err)
	}
	task := waitForTask(t, engine, "task_panic")

	if !strings.Contains(task.LastReport, "internen Fehler") {
		t.Fatalf("a tool panic was not contained and reported: %q", task.LastReport)
	}
}

func TestChatPipelineContainsProviderPanic(t *testing.T) {
	previousHandler := ChatHandler
	ChatHandler = func(http.ResponseWriter, *http.Request) { panic("adapter exploded") }
	t.Cleanup(func() { ChatHandler = previousHandler })

	result := runChatPipeline(map[string]any{"model_id": "x"})
	if result.Err == nil || !strings.Contains(result.Err.Error(), "chat pipeline fault") {
		t.Fatalf("a provider panic escaped the pipeline boundary: %v", result.Err)
	}
}

// readTaskEngineSource returns the shipped task engine source. The invariants
// below are architectural, so they are asserted against the real artifact.
func readTaskEngineSource(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("task_engine.go")
	if err != nil {
		t.Fatalf("task engine source is unavailable: %v", err)
	}
	return string(data)
}

func TestTaskEngineIsProviderNeutral(t *testing.T) {
	source := readTaskEngineSource(t)
	for _, forbidden := range []string{"provider.GroqURL", "llama-3.3-70b", "getAPIKey()"} {
		if strings.Contains(source, forbidden) {
			t.Fatalf("task engine still depends on a hardcoded vendor path: %q", forbidden)
		}
	}
	for _, required := range []string{"runChatPipeline", "resolveRuntimeModel", "summarizeTaskRun", "taskFaultInstruction"} {
		if !strings.Contains(source, required) {
			t.Fatalf("task engine is missing the universal execution path %q", required)
		}
	}
}
