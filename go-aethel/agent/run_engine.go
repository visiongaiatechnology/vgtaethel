package agent

import (
	"encoding/json"
	"errors"
	"go-aethel/security"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// RunStatus is the durable lifecycle of an agent run. A run may only move
// forward, except that an operator may pause/resume it before completion.
type RunStatus string

const (
	RunQueued          RunStatus = "queued"
	RunRunning         RunStatus = "running"
	RunWaitingApproval RunStatus = "waiting_approval"
	// RunWaitingPlan parks a run after the agent proposed a plan. The tool call
	// that wrote the proposal is policy-approved like any other tool, but executing
	// the plan is a separate operator decision. While the run is in this state it
	// does not advance; only the operator's plan approval resumes it.
	RunWaitingPlan RunStatus = "waiting_plan"
	RunPaused      RunStatus = "paused"
	RunCancelled   RunStatus = "cancelled"
	RunCompleted   RunStatus = "completed"
	RunFailed      RunStatus = "failed"
)

type RunStepStatus string

const (
	StepPending         RunStepStatus = "pending"
	StepRunning         RunStepStatus = "running"
	StepWaitingApproval RunStepStatus = "waiting_approval"
	// StepWaitingPlan is a tool step that executed plan_propose and returned the
	// plan_pending_approval observation. It is not verified yet: the tool ran, but
	// the plan it produced has not been reviewed. The operator approval verifies it
	// exactly once (RunEngine.ResumePlan).
	StepWaitingPlan RunStepStatus = "waiting_plan"
	StepVerified    RunStepStatus = "verified"
	StepFailed      RunStepStatus = "failed"
	StepSkipped     RunStepStatus = "skipped"
)

type RunStepKind string

const (
	RunStepPlan         RunStepKind = "plan"
	RunStepTool         RunStepKind = "tool"
	RunStepVerification RunStepKind = "verification"
	RunStepReport       RunStepKind = "report"
)

// AgentProfile is an explicit least-privilege profile. Profiles are data, not
// prompt text, so the execution layer can enforce their capability boundary.
type AgentProfile struct {
	ID                  string                `json:"id"`
	Name                string                `json:"name"`
	Description         string                `json:"description"`
	AllowedCapabilities []security.Capability `json:"allowed_capabilities"`
	MaxSteps            int                   `json:"max_steps"`
	MaxToolCalls        int                   `json:"max_tool_calls"`
}

type RunStep struct {
	ID               string          `json:"id"`
	Kind             RunStepKind     `json:"kind"`
	Title            string          `json:"title"`
	Status           RunStepStatus   `json:"status"`
	ToolName         string          `json:"tool_name,omitempty"`
	ToolCallID       string          `json:"tool_call_id,omitempty"`
	ToolArgs         json.RawMessage `json:"tool_args,omitempty"`
	ExpectedContains string          `json:"expected_contains,omitempty"`
	IdempotencyKey   string          `json:"idempotency_key"`
	Attempts         int             `json:"attempts"`
	MaxAttempts      int             `json:"max_attempts"`
	RetryBackoff     time.Duration   `json:"retry_backoff"`
	RetrySafe        bool            `json:"retry_safe"`
	NextAttemptAt    time.Time       `json:"next_attempt_at,omitempty"`
	OutputSchema     json.RawMessage `json:"output_schema,omitempty"`
	Postcondition    string          `json:"postcondition,omitempty"`
	CheckpointHash   string          `json:"checkpoint_hash,omitempty"`
	CompensationTool string          `json:"compensation_tool,omitempty"`
	CompensationArgs json.RawMessage `json:"compensation_args,omitempty"`
	ApprovalGranted  bool            `json:"approval_granted,omitempty"`
	Result           string          `json:"result,omitempty"`
	Error            string          `json:"error,omitempty"`
	EvidenceBefore   string          `json:"evidence_before,omitempty"`
	EvidenceAfter    string          `json:"evidence_after,omitempty"`
	EvidenceChanged  bool            `json:"evidence_changed,omitempty"`
	StartedAt        time.Time       `json:"started_at,omitempty"`
	FinishedAt       time.Time       `json:"finished_at,omitempty"`
}

type DeadLetter struct {
	StepID         string    `json:"step_id"`
	IdempotencyKey string    `json:"idempotency_key"`
	Attempts       int       `json:"attempts"`
	Error          string    `json:"error"`
	FailedAt       time.Time `json:"failed_at"`
}

type CompensationRecord struct {
	StepID   string          `json:"step_id"`
	ToolName string          `json:"tool_name"`
	ToolArgs json.RawMessage `json:"tool_args"`
	Status   string          `json:"status"`
	Result   string          `json:"result,omitempty"`
	Error    string          `json:"error,omitempty"`
}

type RunTrace struct {
	Sequence  uint64    `json:"sequence"`
	Timestamp time.Time `json:"timestamp"`
	Event     string    `json:"event"`
	StepID    string    `json:"step_id,omitempty"`
	Detail    string    `json:"detail"`
}

type AgentRun struct {
	ID                  string            `json:"id"`
	Objective           string            `json:"objective"`
	ProfileID           string            `json:"profile_id"`
	ModelID             string            `json:"model_id,omitempty"`
	OrchestratorModelID string            `json:"orchestrator_model_id,omitempty"`
	ReasoningEffort     string            `json:"reasoning_effort,omitempty"`
	Mode                string            `json:"mode,omitempty"`
	LiveOperator        bool              `json:"live_operator_active,omitempty"`
	SphereActive        bool              `json:"sphere_active,omitempty"`
	SystemPrompt        string            `json:"system_prompt,omitempty"`
	AgentMessages       []json.RawMessage `json:"agent_messages,omitempty"`
	AgentTurn           int               `json:"agent_turn"`
	MaxAgentTurns       int               `json:"max_agent_turns"`
	// MaxSteps is the run's own step allowance, seeded from the profile at creation.
	// It has to live on the run and not only on the profile: a pause at the step
	// budget could otherwise never be lifted, so the operator was told "Resume to
	// continue" by a run that could not continue, and the task could never finish.
	MaxSteps             int `json:"max_steps"`
	StepBudgetExtensions int `json:"step_budget_extensions,omitempty"`
	// TokenBudgetExtensions counts how often an operator resume widened the token
	// ceilings, so the widening is visible rather than silent.
	TokenBudgetExtensions int `json:"token_budget_extensions,omitempty"`
	// CostBudgetExtensions counts deliberate operator raises of the spending limit.
	CostBudgetExtensions int `json:"cost_budget_extensions,omitempty"`
	// DeadlineExtensions counts how often an operator action pushed the run deadline
	// forward. The deadline is a runaway guard, not a stopwatch on the operator: a run
	// waiting for their approval must not be killed by the clock while it waits.
	DeadlineExtensions int        `json:"deadline_extensions,omitempty"`
	FinalReport        string     `json:"final_report,omitempty"`
	Status             RunStatus  `json:"status"`
	Steps              []RunStep  `json:"steps"`
	Trace              []RunTrace `json:"trace"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	FailureReason      string     `json:"failure_reason,omitempty"`
	ToolCalls          int        `json:"tool_calls"`
	EstimatedCost      float64    `json:"estimated_cost_usd"`
	CostBudgetUSD      float64    `json:"cost_budget_usd"`
	SpentUSD           float64    `json:"spent_usd"`
	ApprovalStepID     string     `json:"approval_step_id,omitempty"`
	// WaitingPlanID and WaitingPlanStepID are set only while Status is
	// RunWaitingPlan. They are the run side of the durable plan↔run link; the plan
	// store carries the mirror link (Plan.RunID/Plan.StepID), and
	// RunEngine.RestorePlanLinks rebuilds the relation from either side after a
	// restart. Both fields are omitted when unset, so run documents written before
	// the waiting-plan flow existed load unchanged.
	WaitingPlanID     string               `json:"waiting_plan_id,omitempty"`
	WaitingPlanStepID string               `json:"waiting_plan_step_id,omitempty"`
	Continuity        ContinuityState      `json:"continuity"`
	DeadlineAt        time.Time            `json:"deadline_at"`
	DeadLetters       []DeadLetter         `json:"dead_letters"`
	Compensations     []CompensationRecord `json:"compensations"`
	// ParentRunID and DelegationDepth describe the sub-agent relation. Delegation
	// is one level only, so a child always has depth 1 and can never delegate.
	ParentRunID     string   `json:"parent_run_id,omitempty"`
	DelegationDepth int      `json:"delegation_depth,omitempty"`
	DelegatedRunIDs []string `json:"delegated_run_ids,omitempty"`
	// ConsecutiveToolFailures counts recoverable faults in a row. A verified
	// success resets it; reaching the bound pauses the run for operator review
	// instead of letting the model retry a broken tool forever.
	ConsecutiveToolFailures int `json:"consecutive_tool_failures,omitempty"`
	// HeartbeatAt is the newest liveness signal, written by the heartbeat and by
	// every state change. Watchdogs read it instead of the last state write, so a
	// long inference is not mistaken for a stall.
	HeartbeatAt time.Time `json:"heartbeat_at,omitempty"`
	// TurnBudgetExtensions counts operator resumes that granted more turns.
	TurnBudgetExtensions int `json:"turn_budget_extensions,omitempty"`
}

type CreateRunRequest struct {
	Objective           string            `json:"objective"`
	ProfileID           string            `json:"profile_id"`
	ModelID             string            `json:"model_id,omitempty"`
	OrchestratorModelID string            `json:"orchestrator_model_id,omitempty"`
	ReasoningEffort     string            `json:"reasoning_effort,omitempty"`
	Mode                string            `json:"mode,omitempty"`
	LiveOperator        bool              `json:"live_operator_active,omitempty"`
	SphereActive        bool              `json:"sphere_active,omitempty"`
	SystemPrompt        string            `json:"system_prompt,omitempty"`
	AgentMessages       []json.RawMessage `json:"agent_messages,omitempty"`
	MaxAgentTurns       int               `json:"max_agent_turns,omitempty"`
	CostBudgetUSD       float64           `json:"cost_budget_usd,omitempty"`
	TimeoutSeconds      int               `json:"timeout_seconds,omitempty"`
	Steps               []RunStep         `json:"steps"`
}

// RunEngine is a process-local scheduler backed by an atomic on-disk journal.
// It intentionally keeps no pointer into a slice after releasing its mutex.
type RunEngine struct {
	mu        sync.RWMutex
	filePath  string
	runs      map[string]AgentRun
	profiles  map[string]AgentProfile
	advancing map[string]bool
	// planStore is the durable plan record a waiting run is linked to. It is wired
	// once at startup (handlers.InitPlanMode -> SetPlanStore) with the same store
	// the plan_propose skill holds; the engine never opens a second store for the
	// same file. A nil store means a proposed plan cannot be linked, which the
	// approval handler repairs from the run side.
	planStore *PlanStore
	// Persistence is serialised separately from state so a sealed write never runs
	// while the state lock is held. revision counts encodes; persistedRevision
	// records what is durable, so a snapshot that arrives late cannot overwrite a
	// newer one.
	persistMu         sync.Mutex
	revision          uint64
	persistedRevision uint64
}

func NewRunEngine(filePath string) *RunEngine {
	e := &RunEngine{
		filePath:  filePath,
		runs:      make(map[string]AgentRun),
		profiles:  defaultAgentProfiles(),
		advancing: make(map[string]bool),
	}
	_ = e.load()
	return e
}

func defaultAgentProfiles() map[string]AgentProfile {
	profiles := []AgentProfile{
		{ID: "collector", Name: "Collector", Description: "Policy-gesteuerte Erhebung aus freigegebenen Quellen ohne Host-Schreib-, GUI-, Mail- oder Prozessrechte.", AllowedCapabilities: []security.Capability{security.CapIntelSources, security.CapIntelRead, security.CapBrowserOpen, security.CapBrowserRead}, MaxSteps: 24, MaxToolCalls: 18},
		{ID: "analyst", Name: "Analyst", Description: "Read-only Analyse normalisierter kanonischer Intelligence-Daten.", AllowedCapabilities: []security.Capability{security.CapIntelRead}, MaxSteps: 24, MaxToolCalls: 18},
		{ID: "case_worker", Name: "Case Worker", Description: "Fallgebundene Evidenz-, Entitäts- und Assessment-Mutationen mit signierter Einmalfreigabe.", AllowedCapabilities: []security.Capability{security.CapIntelRead, security.CapIntelWrite}, MaxSteps: 24, MaxToolCalls: 18},
		{ID: "operator", Name: "Operator", Description: "Explizit freigegebene externe Effekte; jede schreibende, sendende, steuernde oder ausführende Aktion bleibt Policy- und Approval-gebunden.", AllowedCapabilities: []security.Capability{security.CapIntelRead, security.CapIntelWrite, security.CapIntelSources, security.CapFsRead, security.CapFsWrite, security.CapBrowserOpen, security.CapBrowserRead, security.CapBrowserCtl, security.CapScreenRead, security.CapGuiMoveMouse, security.CapGuiClick, security.CapGuiType, security.CapGuiPressKey, security.CapMessagingSend, security.CapSecretUse, security.CapUINavigation, security.CapMCPExec}, MaxSteps: 24, MaxToolCalls: 18},
		{ID: "researcher", Name: "Researcher", Description: "Quellenrecherche und lokale Read-only Analyse ohne Host-Schreibrechte.", AllowedCapabilities: []security.Capability{security.CapFsRead, security.CapMemoryRead, security.CapBrowserOpen, security.CapBrowserRead, security.CapWeatherRead, security.CapMarketRead, security.CapIntelRead, security.CapUINavigation}, MaxSteps: 24, MaxToolCalls: 18},
		{ID: "developer", Name: "Developer", Description: "Entwicklungsarbeit in explizit freigegebenen Workspaces.", AllowedCapabilities: []security.Capability{security.CapFsRead, security.CapFsWrite, security.CapFsMount, security.CapSysExec, security.CapMemoryRead, security.CapMemoryWrite, security.CapTaskCreate, security.CapTaskSchedule, security.CapGuiMoveMouse, security.CapGuiClick, security.CapGuiType, security.CapGuiPressKey, security.CapScreenRead, security.CapBrowserOpen, security.CapBrowserRead, security.CapWeatherRead, security.CapMarketRead, security.CapSphereWrite, security.CapSphereRead, security.CapIntelRead, security.CapIntelWrite, security.CapIntelSources, security.CapCodexHandoff, security.CapUINavigation, security.CapMCPExec}, MaxSteps: 32, MaxToolCalls: 24},
		{ID: "aethel_runtime", Name: "Aethel Runtime", Description: "Bereichsübergreifende interne Aethel-Funktionen mit Workspace-Schreibrechten.", AllowedCapabilities: []security.Capability{security.CapMemoryRead, security.CapMemoryWrite, security.CapFsRead, security.CapFsWrite, security.CapSphereWrite, security.CapSphereRead, security.CapTaskCreate, security.CapTaskSchedule, security.CapBrowserOpen, security.CapBrowserRead, security.CapBrowserCtl, security.CapWeatherRead, security.CapMarketRead, security.CapMediaControl, security.CapIntelRead, security.CapIntelWrite, security.CapIntelSources, security.CapCodexHandoff, security.CapUINavigation, security.CapSecretUse, security.CapMessagingSend}, MaxSteps: 24, MaxToolCalls: 18},
		{ID: "browser_operator", Name: "Browser Operator", Description: "Sichtbare Browser- und Mediensteuerung mit Operator-Freigaben.", AllowedCapabilities: []security.Capability{security.CapBrowserOpen, security.CapBrowserCtl, security.CapBrowserRead, security.CapMediaControl, security.CapScreenRead, security.CapGuiMoveMouse, security.CapGuiClick, security.CapGuiType, security.CapGuiPressKey, security.CapWeatherRead, security.CapMarketRead, security.CapFsRead, security.CapFsWrite, security.CapSphereWrite, security.CapSphereRead}, MaxSteps: 24, MaxToolCalls: 18},
		{ID: "sphere_workspace", Name: "Sphere Workspace", Description: "Gemeinsamer Sphere-Workspace ohne System- oder GUI-Steuerung.", AllowedCapabilities: []security.Capability{security.CapFsRead, security.CapFsWrite, security.CapSphereWrite, security.CapSphereRead, security.CapMemoryRead, security.CapMemoryWrite, security.CapTaskCreate, security.CapBrowserOpen, security.CapBrowserRead, security.CapMediaControl, security.CapWeatherRead, security.CapMarketRead, security.CapIntelRead, security.CapIntelWrite, security.CapIntelSources, security.CapUINavigation, security.CapSecretUse, security.CapMessagingSend}, MaxSteps: 24, MaxToolCalls: 18},
		{ID: "global_watch_operator", Name: "Global Watch Operator", Description: "Read-only Lageabfragen, Analyse und Global-Watch-Berichterstattung.", AllowedCapabilities: []security.Capability{security.CapIntelRead, security.CapBrowserRead, security.CapWeatherRead, security.CapMarketRead, security.CapUINavigation, security.CapFsRead, security.CapMemoryRead}, MaxSteps: 24, MaxToolCalls: 18},
		{ID: "personal_assistant", Name: "Personal Assistant", Description: "Lokaler persönlicher Assistent mit Workspace-Schreibrechten.", AllowedCapabilities: []security.Capability{security.CapMemoryRead, security.CapMemoryWrite, security.CapFsRead, security.CapFsWrite, security.CapSphereWrite, security.CapSphereRead, security.CapMediaControl, security.CapTaskCreate, security.CapTaskSchedule, security.CapWeatherRead, security.CapMarketRead, security.CapSecretUse, security.CapMessagingSend}, MaxSteps: 20, MaxToolCalls: 14},
	}
	result := make(map[string]AgentProfile, len(profiles))
	for _, profile := range profiles {
		result[profile.ID] = profile
	}
	return result
}

func (e *RunEngine) load() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	data, _, err := security.ReadSealedFile(e.filePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var list []AgentRun
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	for _, run := range list {
		if run.ID == "" {
			continue
		}
		if run.Continuity.Tier == "" || run.Continuity.TokenBudget.MaxTotalTokens == 0 {
			migrated := newContinuityState(run.Objective, run.SphereActive)
			migrated.TokenBudget.InputTokens = run.Continuity.TokenBudget.InputTokens
			migrated.TokenBudget.OutputTokens = run.Continuity.TokenBudget.OutputTokens
			migrated.TokenBudget.CachedTokens = run.Continuity.TokenBudget.CachedTokens
			run.Continuity = migrated
		}
		if run.DeadlineAt.IsZero() {
			run.DeadlineAt = run.CreatedAt.Add(time.Hour)
		}
		for index := range run.Trace {
			run.Trace[index].Sequence = uint64(index + 1)
		}
		for index := range run.Steps {
			step := &run.Steps[index]
			if step.IdempotencyKey == "" {
				step.IdempotencyKey = stepIdempotencyKey(*step)
			}
			if step.MaxAttempts == 0 {
				step.MaxAttempts = 1
			}
			if step.Status == StepVerified && step.CheckpointHash == "" {
				step.CheckpointHash = stepCheckpointHash(*step)
			}
		}
		// A process cannot safely resume an in-flight syscall after restart.
		// Preserve its trace and make operator intent explicit.
		if run.Status == RunRunning {
			run.Status = RunPaused
			run.Trace = appendRunTrace(run.Trace, "recovery_paused", "Run was paused after application restart.", "")
		}
		e.runs[run.ID] = run
	}
	return e.saveLocked()
}

// saveLocked persists the engine state while the caller holds the state lock.
//
// It is the original contract and remains correct, but it holds the lock across
// the sealed write, so every reader waits for the disk. New and converted call
// sites use encodeLocked + persist instead: encode under the lock, release it,
// then write.
func (e *RunEngine) saveLocked() error {
	data, revision, err := e.encodeLocked()
	if err != nil {
		return err
	}
	return e.persist(data, revision)
}

// encodeLocked serialises the current engine state and stamps it with the next
// revision. The caller must hold the write lock. It performs no I/O, so the lock
// is held only for the encoding.
func (e *RunEngine) encodeLocked() ([]byte, uint64, error) {
	list := make([]AgentRun, 0, len(e.runs))
	for _, run := range e.runs {
		list = append(list, cloneRun(run))
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
	// Compact JSON, not indented: this file is machine state rewritten several
	// times per agent turn, and indentation roughly doubles the bytes written for
	// no reader benefit. Existing indented files still load.
	data, err := json.Marshal(list)
	if err != nil {
		return nil, 0, err
	}
	e.revision++
	return data, e.revision, nil
}

// persist writes an encoded snapshot. It must be called WITHOUT the state lock:
// the sealed write is the most expensive part of a save, and holding the state
// lock across it makes every reader wait for the disk.
//
// Writes are serialised by their own mutex and ordered by revision. Because a
// converted caller releases the state lock before writing, two saves can reach
// here out of order; without the revision check the older snapshot would win and
// the engine would silently lose the newer state.
func (e *RunEngine) persist(data []byte, revision uint64) error {
	e.persistMu.Lock()
	defer e.persistMu.Unlock()
	if revision <= e.persistedRevision {
		// A newer snapshot is already durable. Writing this one would move the
		// stored state backwards.
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(e.filePath), 0700); err != nil {
		return err
	}
	if err := security.WriteSealedFile(e.filePath, data); err != nil {
		return err
	}
	e.persistedRevision = revision
	return nil
}
