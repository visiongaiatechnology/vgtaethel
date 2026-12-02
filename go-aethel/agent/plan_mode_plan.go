package agent

// STATUS: DIAMANT VGT SUPREME
//
// PLAN-MODE TYPES, BOUNDS AND VALIDATION
//
// One plan proposal is plain data: an objective, a markdown body, a status and
// review metadata. Validation lives here so the tool schema, the store and the
// load-time gate all enforce exactly the same rules; a record that could not have
// been produced by the validation is treated as a damaged document.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"go-aethel/security"
)

const (
	// PlanStoreSchemaVersion is the on-disk document version. A file with a newer
	// version is refused: guessing at an unknown format is how a durable store
	// silently loses decisions. Older versions are upgraded on load because their
	// records are a strict subset of the current one.
	//
	//	1: plans without a run link (written before the waiting-plan flow existed)
	//	2: plans may carry run_id/step_id linking them to the run that proposed them
	PlanStoreSchemaVersion = 2
	// planStoreLegacySchemaVersion is the only older version this build accepts.
	planStoreLegacySchemaVersion = 1

	PlanStatusPending  = "pending"
	PlanStatusApproved = "approved"
	PlanStatusRejected = "rejected"
	PlanStatusExpired  = "expired"

	// PlanObjectiveMaxChars bounds the operator-facing goal line. It matches the
	// tool schema so a proposal the tool accepts can never be rejected here for a
	// different limit.
	PlanObjectiveMaxChars = 500
	// PlanMarkdownMinChars is high enough that "ok" or a one-line restatement is
	// not accepted as a plan: the review is worthless without steps.
	PlanMarkdownMinChars = 100
	// PlanMarkdownMaxChars bounds one proposal; the store additionally bounds the
	// number of proposals, so the file cannot grow without limit.
	PlanMarkdownMaxChars = 20000
	// PlanRejectionReasonMaxChars bounds the "keep planning" feedback.
	PlanRejectionReasonMaxChars = 2000
	// PlanStoreMaxPlans bounds the document. Reviewed plans are pruned oldest
	// first; unreviewed (pending) plans are never silently discarded — a full
	// store refuses the new proposal instead.
	PlanStoreMaxPlans = 200
	// PlanMaxAge is the operator review window. A pending proposal older than
	// this can no longer be approved; it is reported as expired.
	PlanMaxAge = 72 * time.Hour

	PlanStoreDefaultListLimit = 20
	PlanStoreMaxListLimit     = 100

	planStoreFileMode = 0o600
	planStoreDirMode  = 0o700
	planIDPrefix      = "plan-"
	planIDRandomBytes = 10
	planIDAttempts    = 5
)

// Sentinel errors. Handlers and the skill map these to HTTP status codes and
// model-readable faults; callers must use errors.Is rather than matching text.
var (
	ErrPlanStoreUnavailable = errors.New("plan store unavailable")
	ErrPlanStoreCorrupt     = errors.New("plan store is unreadable; refusing to modify it")
	ErrPlanNotFound         = errors.New("plan not found")
	ErrPlanNotPending       = errors.New("plan is not pending operator review")
	ErrPlanExpired          = errors.New("plan proposal expired before review")
	ErrPlanStoreFull        = errors.New("plan store is full of unreviewed proposals")
	ErrPlanInvalidObjective = errors.New("invalid plan objective")
	ErrPlanInvalidMarkdown  = errors.New("invalid plan markdown")
	ErrPlanInvalidRejection = errors.New("invalid plan rejection reason")
	ErrPlanInvalidID        = errors.New("invalid plan id")
	ErrPlanIDExhausted      = errors.New("could not allocate a unique plan id")
	ErrPlanInvalidRunLink   = errors.New("invalid plan run link")
	ErrPlanRunLinkConflict  = errors.New("plan is already linked to a different run")
)

// Plan is one reviewed execution proposal.
type Plan struct {
	ID              string     `json:"id"`
	Objective       string     `json:"objective"`
	PlanMarkdown    string     `json:"plan_markdown"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	RejectionReason string     `json:"rejection_reason,omitempty"`
	// RunID and StepID link a plan to the agent run and to the exact tool step that
	// proposed it. They are empty for a plan proposed through the HTTP tool
	// endpoint, where no run exists. The approval handler uses this link to resume
	// the run the plan was written for; a run parked for plan review uses the same
	// link through WaitingPlanID. Both fields are optional on disk, so a document
	// written before the link existed (schema version 1) still loads unchanged.
	RunID  string `json:"run_id,omitempty"`
	StepID string `json:"step_id,omitempty"`
}

// ValidatePlanProposal is the single validation for a plan proposal. The tool and
// the store both call it, so a plan that passes the schema cannot fail later for
// a different reason.
func ValidatePlanProposal(objective, planMarkdown string) error {
	trimmedObjective := strings.TrimSpace(objective)
	if trimmedObjective == "" {
		return fmt.Errorf("%w: objective must not be empty", ErrPlanInvalidObjective)
	}
	if runes := utf8.RuneCountInString(objective); runes > PlanObjectiveMaxChars {
		return fmt.Errorf("%w: objective is %d characters, maximum is %d", ErrPlanInvalidObjective, runes, PlanObjectiveMaxChars)
	}
	if err := validatePlanCharacters(trimmedObjective); err != nil {
		return fmt.Errorf("%w: %v", ErrPlanInvalidObjective, err)
	}
	if err := validatePlanCharacters(planMarkdown); err != nil {
		return fmt.Errorf("%w: %v", ErrPlanInvalidMarkdown, err)
	}
	trimmedMarkdown := strings.TrimSpace(planMarkdown)
	if !strings.HasPrefix(trimmedMarkdown, "#") {
		return fmt.Errorf("%w: the plan must start with a markdown heading", ErrPlanInvalidMarkdown)
	}
	length := utf8.RuneCountInString(planMarkdown)
	if length < PlanMarkdownMinChars {
		return fmt.Errorf("%w: the plan is %d characters, minimum is %d", ErrPlanInvalidMarkdown, length, PlanMarkdownMinChars)
	}
	if length > PlanMarkdownMaxChars {
		return fmt.Errorf("%w: the plan is %d characters, maximum is %d", ErrPlanInvalidMarkdown, length, PlanMarkdownMaxChars)
	}
	return nil
}

// ValidatePlanRejectionReason validates the "keep planning" feedback. A reason is
// required: a rejection without feedback tells the agent nothing it can act on.
func ValidatePlanRejectionReason(reason string) error {
	trimmed := strings.TrimSpace(reason)
	if trimmed == "" {
		return fmt.Errorf("%w: reason must not be empty", ErrPlanInvalidRejection)
	}
	if runes := utf8.RuneCountInString(reason); runes > PlanRejectionReasonMaxChars {
		return fmt.Errorf("%w: reason is %d characters, maximum is %d", ErrPlanInvalidRejection, runes, PlanRejectionReasonMaxChars)
	}
	if err := validatePlanCharacters(trimmed); err != nil {
		return fmt.Errorf("%w: %v", ErrPlanInvalidRejection, err)
	}
	return nil
}

// validatePlanCharacters rejects NUL and every control character except the ones
// a markdown document needs (newline, tab, carriage return). Control characters
// survive JSON and are rendered by terminals and logs, so they are refused at the
// boundary instead of being normalised here.
func validatePlanCharacters(text string) error {
	for _, r := range text {
		switch {
		case r == 0:
			return errors.New("NUL character is not allowed")
		case r == '\n' || r == '\t' || r == '\r':
			continue
		case r < 0x20:
			return fmt.Errorf("control character U+%04X is not allowed", r)
		case r == 0x7F:
			return errors.New("DEL character is not allowed")
		}
	}
	return nil
}

// validatePersistedPlan is the load-time gate. A record that could not have been
// produced by Create is a damaged document, not a record to repair.
func validatePersistedPlan(plan Plan) error {
	if err := validatePlanID(plan.ID); err != nil {
		return err
	}
	switch plan.Status {
	case PlanStatusPending, PlanStatusApproved, PlanStatusRejected:
	default:
		return fmt.Errorf("plan %q has unknown status %q", plan.ID, plan.Status)
	}
	if err := validatePlanRunLink(plan); err != nil {
		return err
	}
	if err := ValidatePlanProposal(plan.Objective, plan.PlanMarkdown); err != nil {
		return fmt.Errorf("plan %q: %v", plan.ID, err)
	}
	if plan.CreatedAt.IsZero() || plan.UpdatedAt.IsZero() {
		return fmt.Errorf("plan %q has no timestamps", plan.ID)
	}
	if plan.Status == PlanStatusPending {
		if plan.ReviewedAt != nil || plan.RejectionReason != "" {
			return fmt.Errorf("plan %q is pending but already reviewed", plan.ID)
		}
		return nil
	}
	if plan.ReviewedAt == nil {
		return fmt.Errorf("plan %q is %s but has no review timestamp", plan.ID, plan.Status)
	}
	if plan.Status == PlanStatusRejected && strings.TrimSpace(plan.RejectionReason) == "" {
		return fmt.Errorf("plan %q is rejected without a reason", plan.ID)
	}
	if plan.Status == PlanStatusApproved && plan.RejectionReason != "" {
		return fmt.Errorf("plan %q is approved but carries a rejection reason", plan.ID)
	}
	return nil
}

func validatePlanID(id string) error {
	if !security.SafeResourceIDPattern.MatchString(strings.TrimSpace(id)) {
		return fmt.Errorf("%w: %q", ErrPlanInvalidID, id)
	}
	return nil
}

// validatePlanRunLink accepts either no link at all (the historical record) or a
// complete, well-formed plan→run→step relation. A half-written link is a damaged
// document: one of the two halves would point at nothing.
func validatePlanRunLink(plan Plan) error {
	hasRun := strings.TrimSpace(plan.RunID) != ""
	hasStep := strings.TrimSpace(plan.StepID) != ""
	if !hasRun && !hasStep {
		return nil
	}
	if !hasRun || !hasStep {
		return fmt.Errorf("plan %q has an incomplete run link", plan.ID)
	}
	if !security.SafeResourceIDPattern.MatchString(plan.RunID) {
		return fmt.Errorf("%w: plan %q has invalid run id %q", ErrPlanInvalidRunLink, plan.ID, plan.RunID)
	}
	if !security.SafeResourceIDPattern.MatchString(plan.StepID) {
		return fmt.Errorf("%w: plan %q has invalid step id %q", ErrPlanInvalidRunLink, plan.ID, plan.StepID)
	}
	return nil
}

func generatePlanID() (string, error) {
	buffer := make([]byte, planIDRandomBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return planIDPrefix + hex.EncodeToString(buffer), nil
}

func sortPlansNewestLast(plans []Plan) {
	sort.SliceStable(plans, func(left, right int) bool {
		if plans[left].CreatedAt.Equal(plans[right].CreatedAt) {
			return plans[left].ID < plans[right].ID
		}
		return plans[left].CreatedAt.Before(plans[right].CreatedAt)
	})
}

func sortPlansNewestFirst(plans []Plan) {
	sort.SliceStable(plans, func(left, right int) bool {
		if plans[left].CreatedAt.Equal(plans[right].CreatedAt) {
			return plans[left].ID > plans[right].ID
		}
		return plans[left].CreatedAt.After(plans[right].CreatedAt)
	})
}
