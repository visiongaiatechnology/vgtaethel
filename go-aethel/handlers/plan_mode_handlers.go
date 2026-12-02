package handlers

// STATUS: DIAMANT VGT SUPREME
//
// PLAN-MODE OPERATOR API
//
// These are operator endpoints, not agent tools:
//
//	GET  /v1/agent/plans          recent plans (bounded, metadata only)
//	GET  /v1/agent/plan?id=       one plan including its full markdown
//	POST /v1/agent/plan/approve   {id} — release the plan for execution
//	POST /v1/agent/plan/reject    {id, reason} — keep planning, with feedback
//
// Authorization is the application's existing global boundary: every /v1 path is
// routed through APIHandler, which enforces the server auth gate when a password
// is configured (server mode). No endpoint here adds a second, weaker gate.
//
// Status contract:
//
//	200 success (list/detail/approve/reject)
//	400 invalid request (bad JSON, missing/invalid id, invalid reason, bad limit)
//	404 unknown plan
//	405 method not allowed (Allow header set)
//	409 plan already reviewed (approve after approve/reject)
//	410 plan proposal expired before review
//	503 plan store unavailable (never constructed / load fault)
//
// Every error body is JSON: {"status":"error","code":"...","error":"..."}.

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"go-aethel/agent"
	"go-aethel/security"
)

const (
	planModeListDefaultLimit = 20
	planModeActionBodyLimit  = 8 << 10
)

var (
	planModeMu    sync.RWMutex
	planModeStore *agent.PlanStore
)

// InitPlanMode wires the durable plan store into the operator API. It is called
// once from app.startup with the same store the plan_propose skill holds.
//
// It also hands the same store to the run engine and rebuilds the plan↔run links
// from persisted state. That wiring belongs to the composition root, which owns both
// stores; doing it here keeps one instance per file (AGENTS.md rule 5) and lets a
// process that restarted mid-review resolve the durable decisions.
func InitPlanMode(store *agent.PlanStore) {
	planModeMu.Lock()
	planModeStore = store
	planModeMu.Unlock()
	engine := currentRunsEngine()
	if engine == nil {
		return
	}
	engine.SetPlanStore(store)
	if store == nil {
		return
	}
	if err := engine.RestorePlanLinks(store); err != nil {
		log.Printf("[PLAN] Run-Links konnten beim Start nicht wiederhergestellt werden: %v", err)
	}
}

func currentPlanStore() *agent.PlanStore {
	planModeMu.RLock()
	defer planModeMu.RUnlock()
	return planModeStore
}

// planSummary is the bounded list projection: no markdown, so the recent list
// stays small even when plans are long.
type planSummary struct {
	ID              string     `json:"id"`
	Objective       string     `json:"objective"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	RejectionReason string     `json:"rejection_reason,omitempty"`
}

func summarizePlan(plan agent.Plan) planSummary {
	return planSummary{
		ID:              plan.ID,
		Objective:       plan.Objective,
		Status:          plan.Status,
		CreatedAt:       plan.CreatedAt,
		UpdatedAt:       plan.UpdatedAt,
		ReviewedAt:      plan.ReviewedAt,
		RejectionReason: plan.RejectionReason,
	}
}

// HandleAgentPlans serves GET /v1/agent/plans.
func HandleAgentPlans(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writePlanMethodNotAllowed(w, http.MethodGet)
		return
	}
	store := currentPlanStore()
	if store == nil {
		writePlanError(w, http.StatusServiceUnavailable, "store_unavailable", "plan store is not available")
		return
	}
	limit := planModeListDefaultLimit
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > agent.PlanStoreMaxListLimit {
			writePlanError(w, http.StatusBadRequest, "invalid_request", "limit must be an integer between 1 and 100")
			return
		}
		limit = parsed
	}
	plans, err := store.List(limit)
	if err != nil {
		writePlanStoreFailure(w, err)
		return
	}
	summaries := make([]planSummary, 0, len(plans))
	for _, plan := range plans {
		summaries = append(summaries, summarizePlan(plan))
	}
	writePlanJSON(w, http.StatusOK, map[string]interface{}{
		"status":         "success",
		"schema_version": agent.PlanStoreSchemaVersion,
		"count":          len(summaries),
		"limit":          limit,
		"plans":          summaries,
	})
}

// HandleAgentPlan serves GET /v1/agent/plan?id=...
func HandleAgentPlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writePlanMethodNotAllowed(w, http.MethodGet)
		return
	}
	store := currentPlanStore()
	if store == nil {
		writePlanError(w, http.StatusServiceUnavailable, "store_unavailable", "plan store is not available")
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writePlanError(w, http.StatusBadRequest, "invalid_request", "query parameter id is required")
		return
	}
	plan, found, err := store.Get(id)
	if err != nil {
		writePlanStoreFailure(w, err)
		return
	}
	if !found {
		writePlanError(w, http.StatusNotFound, "not_found", "plan not found")
		return
	}
	writePlanJSON(w, http.StatusOK, map[string]interface{}{
		"status": "success",
		"plan":   plan,
	})
}

// HandleAgentPlanApprove serves POST /v1/agent/plan/approve {id}.
func HandleAgentPlanApprove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writePlanMethodNotAllowed(w, http.MethodPost)
		return
	}
	store := currentPlanStore()
	if store == nil {
		writePlanError(w, http.StatusServiceUnavailable, "store_unavailable", "plan store is not available")
		return
	}
	var request struct {
		ID string `json:"id"`
	}
	if err := decodePlanAction(r, &request); err != nil {
		writePlanError(w, http.StatusBadRequest, "invalid_request", "invalid approve request: "+err.Error())
		return
	}
	plan, err := store.Approve(strings.TrimSpace(request.ID))
	if err != nil {
		// Crash window: the approval is already durable but its run was not resumed.
		// Repair only that exact situation; every other duplicate approval remains the
		// documented 409 conflict.
		repaired, repairErr := recoverApprovedPlan(store, strings.TrimSpace(request.ID))
		if repairErr != nil {
			failRunLinkedToExpiredPlan(store, strings.TrimSpace(request.ID))
			writePlanStoreFailure(w, err)
			return
		}
		plan = repaired
	}
	outcome := resumeRunForApprovedPlan(plan)
	security.LogKernelActivity("PLAN_APPROVED", plan.ID, "SUCCESS")
	payload := map[string]interface{}{
		"status": "success",
		"plan":   plan,
	}
	if outcome != nil {
		payload["run"] = outcome
	}
	writePlanJSON(w, http.StatusOK, payload)
}

// HandleAgentPlanReject serves POST /v1/agent/plan/reject {id, reason}.
func HandleAgentPlanReject(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writePlanMethodNotAllowed(w, http.MethodPost)
		return
	}
	store := currentPlanStore()
	if store == nil {
		writePlanError(w, http.StatusServiceUnavailable, "store_unavailable", "plan store is not available")
		return
	}
	var request struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	}
	if err := decodePlanAction(r, &request); err != nil {
		writePlanError(w, http.StatusBadRequest, "invalid_request", "invalid reject request: "+err.Error())
		return
	}
	plan, err := store.Reject(strings.TrimSpace(request.ID), request.Reason)
	if err != nil {
		failRunLinkedToExpiredPlan(store, strings.TrimSpace(request.ID))
		writePlanStoreFailure(w, err)
		return
	}
	outcome := rejectRunForRejectedPlan(plan)
	security.LogKernelActivity("PLAN_REJECTED", plan.ID, "SUCCESS")
	payload := map[string]interface{}{
		"status": "success",
		"plan":   plan,
	}
	if outcome != nil {
		payload["run"] = outcome
	}
	writePlanJSON(w, http.StatusOK, payload)
}

func decodePlanAction(r *http.Request, target interface{}) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, planModeActionBodyLimit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after the JSON object")
	}
	return nil
}

// writePlanStoreFailure maps store sentinel errors onto the status contract.
func writePlanStoreFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, agent.ErrPlanNotFound):
		writePlanError(w, http.StatusNotFound, "not_found", "plan not found")
	case errors.Is(err, agent.ErrPlanInvalidID):
		writePlanError(w, http.StatusBadRequest, "invalid_request", "invalid plan id")
	case errors.Is(err, agent.ErrPlanNotPending):
		writePlanError(w, http.StatusConflict, "not_pending", "plan is not pending operator review")
	case errors.Is(err, agent.ErrPlanExpired):
		writePlanError(w, http.StatusGone, "expired", "plan proposal expired before review; ask the agent to propose a fresh plan")
	case errors.Is(err, agent.ErrPlanInvalidObjective), errors.Is(err, agent.ErrPlanInvalidMarkdown), errors.Is(err, agent.ErrPlanInvalidRejection):
		writePlanError(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, agent.ErrPlanStoreFull):
		writePlanError(w, http.StatusConflict, "store_full", err.Error())
	case errors.Is(err, agent.ErrPlanStoreUnavailable), errors.Is(err, agent.ErrPlanStoreCorrupt):
		writePlanError(w, http.StatusServiceUnavailable, "store_unavailable", err.Error())
	default:
		writePlanError(w, http.StatusInternalServerError, "internal_error", "plan operation failed")
	}
}

func writePlanMethodNotAllowed(w http.ResponseWriter, allowed string) {
	w.Header().Set("Allow", allowed)
	writePlanError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
}

func writePlanJSON(w http.ResponseWriter, status int, payload map[string]interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	// The response status is already committed; there is no channel left to report
	// an encode failure on. This is the one accepted discard (a struct of strings,
	// numbers and times cannot fail to encode in practice).
	_ = json.NewEncoder(w).Encode(payload)
}

func writePlanError(w http.ResponseWriter, status int, code, message string) {
	writePlanJSON(w, status, map[string]interface{}{
		"status": "error",
		"code":   code,
		"error":  message,
	})
}
