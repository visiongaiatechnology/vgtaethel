package handlers

// STATUS: DIAMANT VGT SUPREME
//
// HTTP contract tests for the operator plan-review endpoints. They drive the real
// handlers through httptest and assert the documented status codes and bodies.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go-aethel/agent"
	"go-aethel/security"
	"go-aethel/skills"
)

func planHandlerTestMarkdown(title string) string {
	return "# " + title + "\n\n" +
		"## Ziel\n\n" +
		"Die Operator-Anforderung nachvollziehbar umsetzen und jeden Schritt pruefen.\n\n" +
		"1. Ausgangslage sammeln.\n" +
		"2. Aenderung umsetzen.\n" +
		"3. Ergebnis verifizieren.\n"
}

func initPlanModeForTest(t *testing.T) (*agent.PlanStore, string) {
	t.Helper()
	previous := currentPlanStore()
	path := filepath.Join(t.TempDir(), "agent_plans.json")
	store := agent.NewPlanStore(path)
	if err := store.Fault(); err != nil {
		t.Fatalf("test plan store fault: %v", err)
	}
	InitPlanMode(store)
	t.Cleanup(func() { InitPlanMode(previous) })
	return store, path
}

func createPlanForHandlerTest(t *testing.T, store *agent.PlanStore, title string) agent.Plan {
	t.Helper()
	plan, err := store.Create("Ziel: "+title, planHandlerTestMarkdown(title))
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	return plan
}

func servePlanRequest(handler http.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
	var request *http.Request
	if body == "" {
		request = httptest.NewRequest(method, target, nil)
	} else {
		request = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	return recorder
}

func decodePlanResponse(t *testing.T, recorder *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var payload map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response is not JSON (%d, %q): %v", recorder.Code, recorder.Body.String(), err)
	}
	return payload
}

func TestPlanModeListAndDetailContracts(t *testing.T) {
	store, _ := initPlanModeForTest(t)
	first := createPlanForHandlerTest(t, store, "Erster Plan")
	second := createPlanForHandlerTest(t, store, "Zweiter Plan")

	list := servePlanRequest(HandleAgentPlans, http.MethodGet, "/v1/agent/plans", "")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d, body=%s", list.Code, list.Body.String())
	}
	if contentType := list.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("list content type = %q", contentType)
	}
	payload := decodePlanResponse(t, list)
	if payload["status"] != "success" {
		t.Fatalf("list status field = %v", payload["status"])
	}
	if payload["schema_version"] != float64(agent.PlanStoreSchemaVersion) {
		t.Fatalf("list schema version = %v", payload["schema_version"])
	}
	plans, ok := payload["plans"].([]interface{})
	if !ok || len(plans) != 2 {
		t.Fatalf("list plans = %v", payload["plans"])
	}
	newest := plans[0].(map[string]interface{})
	if newest["id"] != second.ID {
		t.Fatalf("list is not newest-first: %v", plans)
	}
	if _, present := newest["plan_markdown"]; present {
		t.Fatal("the bounded list projection must not carry plan markdown")
	}
	if payload["count"] != float64(2) {
		t.Fatalf("list count = %v", payload["count"])
	}
	if list.Body.String() != "" && strings.Contains(list.Body.String(), "## Ziel") {
		t.Fatal("list response leaked plan markdown")
	}

	detail := servePlanRequest(HandleAgentPlan, http.MethodGet, "/v1/agent/plan?id="+first.ID, "")
	if detail.Code != http.StatusOK {
		t.Fatalf("detail status = %d, body=%s", detail.Code, detail.Body.String())
	}
	detailPayload := decodePlanResponse(t, detail)
	plan, ok := detailPayload["plan"].(map[string]interface{})
	if !ok {
		t.Fatalf("detail payload = %v", detailPayload)
	}
	if plan["id"] != first.ID || plan["status"] != agent.PlanStatusPending {
		t.Fatalf("detail plan = %v", plan)
	}
	if markdown, _ := plan["plan_markdown"].(string); !strings.HasPrefix(markdown, "# Erster Plan") {
		t.Fatalf("detail markdown = %q", markdown)
	}

	if notFound := servePlanRequest(HandleAgentPlan, http.MethodGet, "/v1/agent/plan?id=plan-unknown", ""); notFound.Code != http.StatusNotFound {
		t.Fatalf("unknown plan status = %d", notFound.Code)
	}
	if missing := servePlanRequest(HandleAgentPlan, http.MethodGet, "/v1/agent/plan", ""); missing.Code != http.StatusBadRequest {
		t.Fatalf("missing id status = %d", missing.Code)
	}
	if invalid := servePlanRequest(HandleAgentPlan, http.MethodGet, "/v1/agent/plan?id=../etc/passwd", ""); invalid.Code != http.StatusBadRequest {
		t.Fatalf("path-like id status = %d", invalid.Code)
	}
	if badLimit := servePlanRequest(HandleAgentPlans, http.MethodGet, "/v1/agent/plans?limit=0", ""); badLimit.Code != http.StatusBadRequest {
		t.Fatalf("limit=0 status = %d", badLimit.Code)
	}
	if hugeLimit := servePlanRequest(HandleAgentPlans, http.MethodGet, "/v1/agent/plans?limit=1000", ""); hugeLimit.Code != http.StatusBadRequest {
		t.Fatalf("limit=1000 status = %d", hugeLimit.Code)
	}
	limited := servePlanRequest(HandleAgentPlans, http.MethodGet, "/v1/agent/plans?limit=1", "")
	if limited.Code != http.StatusOK {
		t.Fatalf("limit=1 status = %d", limited.Code)
	}
	limitedPlans := decodePlanResponse(t, limited)["plans"].([]interface{})
	if len(limitedPlans) != 1 {
		t.Fatalf("bounded list returned %d plans", len(limitedPlans))
	}
	for _, target := range []string{"/v1/agent/plans", "/v1/agent/plan?id=" + first.ID} {
		wrongMethod := servePlanRequest(HandleAgentPlans, http.MethodPost, target, "{}")
		if target != "/v1/agent/plans" {
			wrongMethod = servePlanRequest(HandleAgentPlan, http.MethodPost, target, "{}")
		}
		if wrongMethod.Code != http.StatusMethodNotAllowed || wrongMethod.Header().Get("Allow") != http.MethodGet {
			t.Fatalf("%s wrong method status = %d, allow=%q", target, wrongMethod.Code, wrongMethod.Header().Get("Allow"))
		}
	}
}

func TestPlanModeApproveContract(t *testing.T) {
	store, _ := initPlanModeForTest(t)
	plan := createPlanForHandlerTest(t, store, "Freigabe")

	approved := servePlanRequest(HandleAgentPlanApprove, http.MethodPost, "/v1/agent/plan/approve", `{"id":"`+plan.ID+`"}`)
	if approved.Code != http.StatusOK {
		t.Fatalf("approve status = %d, body=%s", approved.Code, approved.Body.String())
	}
	payload := decodePlanResponse(t, approved)
	if payload["status"] != "success" {
		t.Fatalf("approve status field = %v", payload["status"])
	}
	approvedPlan := payload["plan"].(map[string]interface{})
	if approvedPlan["status"] != agent.PlanStatusApproved {
		t.Fatalf("approved plan status = %v", approvedPlan["status"])
	}
	if approvedPlan["reviewed_at"] == nil {
		t.Fatal("approved plan has no review timestamp")
	}

	again := servePlanRequest(HandleAgentPlanApprove, http.MethodPost, "/v1/agent/plan/approve", `{"id":"`+plan.ID+`"}`)
	if again.Code != http.StatusConflict {
		t.Fatalf("second approve status = %d", again.Code)
	}
	if code := decodePlanResponse(t, again)["code"]; code != "not_pending" {
		t.Fatalf("second approve code = %v", code)
	}

	unknown := servePlanRequest(HandleAgentPlanApprove, http.MethodPost, "/v1/agent/plan/approve", `{"id":"plan-unknown"}`)
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown approve status = %d", unknown.Code)
	}
	for name, body := range map[string]string{
		"missing id":       `{}`,
		"invalid json":     `not-json`,
		"unknown field":    `{"id":"` + plan.ID + `","extra":true}`,
		"trailing garbage": `{"id":"` + plan.ID + `"} {"id":"x"}`,
	} {
		response := servePlanRequest(HandleAgentPlanApprove, http.MethodPost, "/v1/agent/plan/approve", body)
		if response.Code != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400", name, response.Code)
		}
	}
	wrongMethod := servePlanRequest(HandleAgentPlanApprove, http.MethodGet, "/v1/agent/plan/approve", "")
	if wrongMethod.Code != http.StatusMethodNotAllowed || wrongMethod.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("wrong method status = %d", wrongMethod.Code)
	}
}

func TestPlanModeRejectContract(t *testing.T) {
	store, _ := initPlanModeForTest(t)
	plan := createPlanForHandlerTest(t, store, "Ablehnung")

	missingReason := servePlanRequest(HandleAgentPlanReject, http.MethodPost, "/v1/agent/plan/reject", `{"id":"`+plan.ID+`"}`)
	if missingReason.Code != http.StatusBadRequest {
		t.Fatalf("missing reason status = %d", missingReason.Code)
	}

	rejected := servePlanRequest(HandleAgentPlanReject, http.MethodPost, "/v1/agent/plan/reject",
		`{"id":"`+plan.ID+`","reason":"Bitte die Schritte kleiner schneiden."}`)
	if rejected.Code != http.StatusOK {
		t.Fatalf("reject status = %d, body=%s", rejected.Code, rejected.Body.String())
	}
	rejectedPlan := decodePlanResponse(t, rejected)["plan"].(map[string]interface{})
	if rejectedPlan["status"] != agent.PlanStatusRejected {
		t.Fatalf("rejected status = %v", rejectedPlan["status"])
	}
	if rejectedPlan["rejection_reason"] != "Bitte die Schritte kleiner schneiden." {
		t.Fatalf("rejection reason = %v", rejectedPlan["rejection_reason"])
	}

	tooLong := servePlanRequest(HandleAgentPlanReject, http.MethodPost, "/v1/agent/plan/reject",
		`{"id":"`+plan.ID+`","reason":"`+strings.Repeat("x", agent.PlanRejectionReasonMaxChars+1)+`"}`)
	if tooLong.Code != http.StatusBadRequest {
		t.Fatalf("oversized reason status = %d", tooLong.Code)
	}
	approveAfterReject := servePlanRequest(HandleAgentPlanApprove, http.MethodPost, "/v1/agent/plan/approve", `{"id":"`+plan.ID+`"}`)
	if approveAfterReject.Code != http.StatusConflict {
		t.Fatalf("approve after reject status = %d", approveAfterReject.Code)
	}
}

func TestPlanModeExpiredContract(t *testing.T) {
	store, path := initPlanModeForTest(t)
	plan := createPlanForHandlerTest(t, store, "Abgelaufen")

	// Move the persisted creation time past the review window, then reload.
	document, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(document, &payload); err != nil {
		t.Fatal(err)
	}
	plans := payload["plans"].([]interface{})
	entry := plans[0].(map[string]interface{})
	entry["created_at"] = time.Now().UTC().Add(-(agent.PlanMaxAge + time.Hour)).Format(time.RFC3339Nano)
	updated, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, updated, 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded := agent.NewPlanStore(path)
	if fault := reloaded.Fault(); fault != nil {
		t.Fatalf("reloaded store fault: %v", fault)
	}
	InitPlanMode(reloaded)

	detail := servePlanRequest(HandleAgentPlan, http.MethodGet, "/v1/agent/plan?id="+plan.ID, "")
	if detail.Code != http.StatusOK {
		t.Fatalf("expired detail status = %d", detail.Code)
	}
	if status := decodePlanResponse(t, detail)["plan"].(map[string]interface{})["status"]; status != agent.PlanStatusExpired {
		t.Fatalf("expired detail status field = %v", status)
	}
	approve := servePlanRequest(HandleAgentPlanApprove, http.MethodPost, "/v1/agent/plan/approve", `{"id":"`+plan.ID+`"}`)
	if approve.Code != http.StatusGone {
		t.Fatalf("expired approve status = %d", approve.Code)
	}
	if code := decodePlanResponse(t, approve)["code"]; code != "expired" {
		t.Fatalf("expired approve code = %v", code)
	}
}

func TestPlanProposeToolExecuteIsApprovalGated(t *testing.T) {
	store := agent.NewPlanStore(filepath.Join(t.TempDir(), "agent_plans.json"))
	root := t.TempDir()
	registry := skills.NewSkillRegistry()
	registry.Register(&agent.PlanProposeSkill{Store: store})
	previous := state
	state = &appState{
		skills: registry,
		policy: security.NewPolicyEngine(
			security.NewSecurityGuard(),
			security.NewLeaseManager(filepath.Join(root, "leases.json")),
			security.NewAuditLogger(filepath.Join(root, "audit.json")),
		),
		approvals: security.NewApprovalManager(filepath.Join(root, "approvals.json")),
	}
	t.Cleanup(func() { state = previous })

	args, err := json.Marshal(agent.PlanProposeArgs{Objective: "Deployment vorbereiten", PlanMarkdown: planHandlerTestMarkdown("Deployment")})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"name":"plan_propose","args":` + string(args) + `}`
	first := postJSON(t, handleToolExecute, "/v1/tools/execute", body)
	firstStatus := decodeToolStatus(t, first)
	if got, _ := firstStatus["status"].(string); got != "security_intervention" {
		t.Fatalf("plan_propose executed without operator approval: %v", firstStatus)
	}
	if capability, _ := firstStatus["capability"].(string); capability != string(security.CapTaskCreate) {
		t.Fatalf("approval capability = %q, want %q", capability, security.CapTaskCreate)
	}
	if risk, _ := firstStatus["risk_level"].(string); risk != string(security.RiskModerate) {
		t.Fatalf("approval risk = %q, want Moderate", risk)
	}
	if planStore := store; planStore != nil {
		if plans, listErr := planStore.List(10); listErr != nil || len(plans) != 0 {
			t.Fatalf("a plan was persisted before the operator approved the tool call: %v (err=%v)", plans, listErr)
		}
	}
	token, _ := firstStatus["approval_token"].(string)
	if token == "" {
		t.Fatal("no approval token was issued")
	}

	second := postJSON(t, handleToolExecute, "/v1/tools/execute",
		`{"name":"plan_propose","args":`+string(args)+`,"approval_token":"`+token+`"}`)
	secondStatus := decodeToolStatus(t, second)
	if got, _ := secondStatus["status"].(string); got != "success" {
		t.Fatalf("approved plan_propose did not run: %v", secondStatus)
	}
	result, _ := secondStatus["result"].(string)
	proposal := planProposalFromResult(t, result)
	if proposal["plan_id"] == "" || proposal["headline"] != agent.PlanProposalHeadline {
		t.Fatalf("tool result is not the structured plan observation: %q", result)
	}
	plans, err := store.List(10)
	if err != nil || len(plans) != 1 || plans[0].Status != agent.PlanStatusPending {
		t.Fatalf("approved proposal was not stored as pending: %v (err=%v)", plans, err)
	}
}

func planProposalFromResult(t *testing.T, result string) map[string]string {
	t.Helper()
	var decoded struct {
		PlanID   string `json:"plan_id"`
		Headline string `json:"headline"`
		Status   string `json:"status"`
	}
	if err := json.Unmarshal([]byte(result), &decoded); err != nil {
		t.Fatalf("plan tool result is not JSON: %v (%q)", err, result)
	}
	return map[string]string{"plan_id": decoded.PlanID, "headline": decoded.Headline, "status": decoded.Status}
}

func TestPlanModeStoreUnavailable(t *testing.T) {
	previous := currentPlanStore()
	InitPlanMode(nil)
	t.Cleanup(func() { InitPlanMode(previous) })

	cases := []struct {
		name    string
		handler http.HandlerFunc
		method  string
		target  string
		body    string
	}{
		{"list", HandleAgentPlans, http.MethodGet, "/v1/agent/plans", ""},
		{"detail", HandleAgentPlan, http.MethodGet, "/v1/agent/plan?id=plan-aaaaaaaaaa", ""},
		{"approve", HandleAgentPlanApprove, http.MethodPost, "/v1/agent/plan/approve", `{"id":"plan-aaaaaaaaaa"}`},
		{"reject", HandleAgentPlanReject, http.MethodPost, "/v1/agent/plan/reject", `{"id":"plan-aaaaaaaaaa","reason":"x"}`},
	}
	for _, testCase := range cases {
		response := servePlanRequest(testCase.handler, testCase.method, testCase.target, testCase.body)
		if response.Code != http.StatusServiceUnavailable {
			t.Errorf("%s with no store status = %d, want 503", testCase.name, response.Code)
		}
		if payload := decodePlanResponse(t, response); payload["status"] != "error" {
			t.Errorf("%s error body = %v", testCase.name, payload)
		}
	}
}
