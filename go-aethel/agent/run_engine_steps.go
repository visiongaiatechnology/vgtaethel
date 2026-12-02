package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go-aethel/intelligence"
	"go-aethel/security"
	"go-aethel/skills"
	"strings"
)

// isRecoverableReadScopeError deliberately recognizes only source inspection
// tools at the jail boundary. It never turns a write, command, parser, or
// permission failure into an agent retry loop.
func isRecoverableReadScopeError(step *RunStep, err error) bool {
	if step == nil || err == nil || (step.ToolName != "fs_list_dir" && step.ToolName != "fs_read_file" && step.ToolName != "code_cartography") {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "path escaped the configured Windows workspace jail") ||
		strings.Contains(message, "Path is not inside the workspace or any mounted directory")
}

func executeRunStep(step RunStep, run AgentRun, profile AgentProfile, policy *security.PolicyEngine, registry *skills.SkillRegistry, engine *RunEngine) (result string, waitingApproval bool, err error) {
	switch step.Kind {
	case RunStepPlan:
		return "Plan is persisted and ready for controlled execution.", false, nil
	case RunStepReport:
		return "Run report assembled from verified trace.", false, nil
	case RunStepVerification:
		return "Verification checkpoint completed.", false, nil
	case RunStepTool:
		// Delegation is executed by the engine, which is the only layer that knows
		// the parent run, its remaining budget and its delegation allowance.
		if step.ToolName == DelegationToolName && engine != nil {
			return executeDelegationStep(engine, run, step)
		}
		// Registry lookup comes before the policy scan: a hallucinated tool name is a model
		// error (recoverable, tool_unknown), not a forbidden action. The guard now fails
		// closed for unclassified registered tools; an unknown name must keep its own signal.
		skill, exists := registry.Get(step.ToolName)
		if !exists {
			return "", false, newToolFault(FaultToolUnknown, isAgentIssuedStep(step),
				fmt.Sprintf("tool %q is not registered", step.ToolName))
		}
		allowed, decision, report := policy.Evaluate(step.ToolName, string(step.ToolArgs), false)
		if !profileAllows(profile, report.Capability) {
			// Authority denial: recoverable only for an agent-issued step, where
			// the model can choose a permitted route. A declarative step that the
			// profile cannot execute is a misconfiguration and fails closed.
			// Least privilege is a hard boundary: a profile that does not hold a
			// capability must never have the call retried with different arguments.
			return "", false, newToolFault(FaultCapabilityDenied, false,
				fmt.Sprintf("profile %s is not allowed to use capability %s", profile.ID, report.Capability))
		}
		if !allowed && !(step.ApprovalGranted && decision == "needs_approval") {
			if decision == "needs_approval" {
				return "Operator approval required for " + string(report.Capability) + ".", true, nil
			}
			// A forbidden risk level is a hard security decision, not an
			// environmental one, so it is never handed back to the model.
			recoverable := isAgentIssuedStep(step) && report.RiskLevel != security.RiskForbidden
			return "", false, newToolFault(FaultPolicyBlocked, recoverable, "policy blocked tool execution")
		}
		// Reject a call whose arguments cannot satisfy the declared schema before the skill
		// runs. The tool stays untouched and the model gets the failing field as a repair hint.
		if validationErr := ValidateToolArguments(skill.Parameters(), step.ToolArgs); validationErr != nil {
			return "", false, newToolFault(FaultInvalidArguments, isAgentIssuedStep(step),
				"tool arguments invalid: "+validationErr.Error())
		}
		toolResult, toolErr := skill.Execute(step.ToolArgs)
		if toolErr == nil && step.ExpectedContains != "" && !strings.Contains(toolResult, step.ExpectedContains) {
			toolErr = newToolFault(FaultPostconditionFailed, isAgentIssuedStep(step),
				"verification failed: expected result marker was not observed")
		}
		// U7: AgentAction trail from RunEngine (same as tools/execute HTTP path)
		if intelligence.SharedIntelStore != nil {
			status := "completed"
			resText := toolResult
			if toolErr != nil {
				status = "failed"
				resText = toolErr.Error()
			}
			approvedBy := ""
			if step.ApprovalGranted {
				approvedBy = "operator"
			}
			intelligence.SharedIntelStore.RecordAgentAction(step.ToolName, string(step.ToolArgs), resText, approvedBy, status)
		}
		return toolResult, false, toolErr
	default:
		return "", false, errors.New("unsupported step kind")
	}
}

func profileAllows(profile AgentProfile, capability security.Capability) bool {
	// A zero capability means the scanner has no mapping for this tool. The pre-fix code
	// returned true here ("the policy engine already gates it"), which combined with the
	// guard's RiskSafe fall-through into an execute-unclassified-tool path (VGT-100
	// FIND-002). Fail closed: an unclassified tool is not covered by any profile authority.
	if capability == "" {
		return false
	}
	for _, allowed := range profile.AllowedCapabilities {
		if allowed == capability {
			return true
		}
	}
	return false
}

func desktopEvidenceForStep(step RunStep) string {
	if step.Kind != RunStepTool || (step.ToolName != "gui_control" && step.ToolName != "gui_window_control") {
		return ""
	}
	if err := skills.CapturePrimaryDisplay(); err != nil {
		return "unavailable"
	}
	data, err := skills.GetLatestScreenshot()
	if err != nil || len(data) == 0 {
		return "unavailable"
	}
	digest := sha256.Sum256(data)
	return fmt.Sprintf("sha256:%x", digest)
}

func evidenceBeforeForStep(step RunStep) string {
	if desktop := desktopEvidenceForStep(step); desktop != "" {
		return desktop
	}
	digest := sha256.Sum256(step.ToolArgs)
	return "input-sha256:" + hex.EncodeToString(digest[:])
}

func evidenceAfterForStep(step RunStep, result string) string {
	if desktop := desktopEvidenceForStep(step); desktop != "" {
		return desktop
	}
	digest := sha256.Sum256([]byte(result))
	return "output-sha256:" + hex.EncodeToString(digest[:])
}

func validateStepOutput(step RunStep) error {
	postcondition := strings.TrimSpace(step.Postcondition)
	switch {
	case postcondition == "", postcondition == "none":
	case postcondition == "non_empty":
		if strings.TrimSpace(step.Result) == "" {
			return errors.New("postcondition failed: output is empty")
		}
	case postcondition == "json_valid":
		if !json.Valid([]byte(step.Result)) {
			return errors.New("postcondition failed: output is not valid JSON")
		}
	case strings.HasPrefix(postcondition, "contains:"):
		marker := strings.TrimPrefix(postcondition, "contains:")
		if marker == "" || !strings.Contains(step.Result, marker) {
			return errors.New("postcondition failed: required marker is absent")
		}
	default:
		return errors.New("postcondition type is invalid")
	}
	if len(step.OutputSchema) == 0 {
		return nil
	}
	var schema struct {
		Type     string   `json:"type"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(step.OutputSchema, &schema); err != nil {
		return errors.New("output schema is invalid")
	}
	var output any
	if err := json.Unmarshal([]byte(step.Result), &output); err != nil {
		return errors.New("output schema rejected non-JSON output")
	}
	switch schema.Type {
	case "object":
		object, ok := output.(map[string]any)
		if !ok {
			return errors.New("output schema requires an object")
		}
		for _, field := range schema.Required {
			if _, exists := object[field]; !exists {
				return errors.New("output schema required field is absent")
			}
		}
	case "array":
		if _, ok := output.([]any); !ok {
			return errors.New("output schema requires an array")
		}
	case "string":
		if _, ok := output.(string); !ok {
			return errors.New("output schema requires a string")
		}
	case "":
	default:
		return errors.New("output schema type is unsupported")
	}
	return nil
}
