package agent

import (
	"encoding/json"
	"fmt"
	"log"
	"sync"
)

type AgentToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// AgentInferenceResult is the reassembled outcome of a streamed agent inference.
type AgentInferenceResult struct {
	Text            string
	Thinking        string
	ToolCalls       []AgentToolCall
	InputTokens     int
	OutputTokens    int
	CachedTokens    int
	CostUSD         float64
	CostCalculated  bool
	Err             error
	PreludeMessages []json.RawMessage
}

// Keep unexported alias used inside package.
type agentInferenceResult = AgentInferenceResult

type ChatAgentStartRequest struct {
	Objective           string            `json:"objective"`
	ProfileID           string            `json:"profile_id"`
	ModelID             string            `json:"model_id"`
	OrchestratorModelID string            `json:"orchestrator_model_id,omitempty"`
	ReasoningEffort     string            `json:"reasoning_effort,omitempty"`
	SystemPrompt        string            `json:"system_prompt"`
	Messages            []json.RawMessage `json:"messages"`
	CostBudgetUSD       float64           `json:"cost_budget_usd"`
	MaxAgentTurns       int               `json:"max_agent_turns"`
	Mode                string            `json:"mode,omitempty"`
	LiveOperatorActive  bool              `json:"live_operator_active"`
	SphereActive        bool              `json:"sphere_active"`
}

// chatAgentWorkers bounds one driven worker per run.
//
// active is the worker ownership registry. pending is the wake-up signal: a plan
// approval can arrive in the small window between the driven loop deciding to stop
// (the run just parked for plan review) and the worker unregistering itself. Without
// the signal the approval would find the worker still "active", skip starting a new
// one, and the resumed run would never be driven. The worker consumes the flag in
// the same loop that removes it from the registry, so there is no window in which a
// wake is lost.
var chatAgentWorkers = struct {
	sync.Mutex
	active  map[string]bool
	pending map[string]bool
}{active: make(map[string]bool), pending: make(map[string]bool)}

// ActiveChatAgentWorkers reports how many detached chat-agent workers are still
// running.
//
// DriveChatAgentRun is started with `go` by the HTTP handlers, and the worker removes
// itself from this registry only after it has finished writing durable state. Tests and
// shutdown paths need that join point: polling only the run status was not enough, and a
// worker that wrote one more file after a test's t.TempDir cleanup surfaced as
// "the directory is not empty".
func ActiveChatAgentWorkers() int {
	chatAgentWorkers.Lock()
	defer chatAgentWorkers.Unlock()
	return len(chatAgentWorkers.active)
}

// RequestChatAgentWake asks the worker for id to drive the run one more time and
// reports whether a worker is active to receive the request.
//
// It exists for decisions that resume a run from outside the driving loop — plan
// approval is the first — and it is deliberately bounded: it never starts a
// goroutine. The caller starts one only when it gets false, which means no worker
// exists and the run is not being driven. One worker per run, no polling loops.
func RequestChatAgentWake(id string) bool {
	if id == "" {
		return false
	}
	chatAgentWorkers.Lock()
	defer chatAgentWorkers.Unlock()
	if !chatAgentWorkers.active[id] {
		return false
	}
	chatAgentWorkers.pending[id] = true
	return true
}

// DriveChatAgentRun drives one run until it stops making progress, and takes another
// pass when a wake-up arrived while it was driving.
func DriveChatAgentRun(id string, liveOperator bool) {
	// Take one synchronised snapshot of the runtime for the whole run. Reading the
	// package-level pointer on every step raced with InitState, which is a data race
	// even though it only happens at boot.
	runtime := runtimeState()
	chatAgentWorkers.Lock()
	if chatAgentWorkers.active[id] {
		chatAgentWorkers.Unlock()
		return
	}
	chatAgentWorkers.active[id] = true
	chatAgentWorkers.Unlock()
	for {
		runChatAgentWorker(id, liveOperator, runtime)
		if !consumeChatAgentWake(id) {
			return
		}
	}
}

// consumeChatAgentWake removes the requested extra pass. When there is none it also
// unregisters the worker; the check and the unregistration happen under one lock, so
// a wake that arrives after this point sees "no worker" and starts a fresh one
// instead of being silently dropped.
func consumeChatAgentWake(id string) bool {
	chatAgentWorkers.Lock()
	defer chatAgentWorkers.Unlock()
	if chatAgentWorkers.pending[id] {
		delete(chatAgentWorkers.pending, id)
		return true
	}
	delete(chatAgentWorkers.active, id)
	delete(chatAgentWorkers.pending, id)
	return false
}

// runChatAgentWorker is one supervised driving pass. Every synchronous return path of
// the old DriveChatAgentRun body lives here, so a fault pauses a reviewable run
// instead of terminating the process and the wake loop above stays intact.
func runChatAgentWorker(id string, liveOperator bool, runtime *agentState) {
	// A worker can only be started by a handler that had a runtime, but the check is
	// cheap and turns a nil dereference into a clean no-op.
	if runtime == nil || runtime.runs == nil {
		log.Printf("[AGENT WORKER] run %s cannot start: the agent runtime is not initialised", id)
		return
	}
	// This worker owns a goroutine that is not managed by net/http. A panic in a
	// tool implementation or a provider adapter would otherwise terminate the
	// whole application, which the operator experiences as Aethel crashing.
	// Recovery at this boundary converts it into a reviewable, resumable pause
	// and always releases the step-advancing lock.
	//
	// The recovery itself must not be able to panic: if the runtime was never
	// initialised, `state.runs` is nil here, and a nil dereference inside this
	// defer would escape the boundary it exists to provide. The guard is therefore
	// on the state, not around it.
	defer func() {
		if recovered := recover(); recovered != nil {
			if runtime == nil || runtime.runs == nil {
				log.Printf("[AGENT WORKER] run %s faulted before the runtime was initialised: %v", id, recovered)
				return
			}
			runtime.runs.ReleaseAdvancing(id)
			_, _ = runtime.runs.PauseWithReason(id, "worker_fault",
				"Interner Fehler im Agenten-Worker: "+ClampRunDetail(fmt.Sprintf("%v", recovered))+
					" Der durable Kontext bleibt erhalten; Resume setzt die Arbeit fort.")
		}
	}()

	driveChatAgentRun(id, liveOperator, runtime)
}
