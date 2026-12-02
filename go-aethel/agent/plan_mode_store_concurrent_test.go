package agent

// STATUS: DIAMANT VGT SUPREME

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"go-aethel/security"
)

func TestPlanStoreConcurrentReviews(t *testing.T) {
	store, path := newTestPlanStore(t)
	const plans = 16
	ids := make([]string, 0, plans)
	for index := 0; index < plans; index++ {
		ids = append(ids, createTestPlan(t, store, "Parallel "+itoaPlan(index)).ID)
	}
	var waitGroup sync.WaitGroup
	errs := make(chan error, plans)
	for _, id := range ids {
		waitGroup.Add(1)
		go func(planID string) {
			defer waitGroup.Done()
			if _, err := store.Approve(planID); err != nil {
				errs <- err
			}
		}(id)
	}
	waitGroup.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent approve: %v", err)
	}
	reloaded := NewPlanStore(path)
	listed, err := reloaded.List(plans)
	if err != nil {
		t.Fatal(err)
	}
	approved := 0
	for _, plan := range listed {
		if plan.Status == PlanStatusApproved {
			approved++
		}
	}
	if approved != plans {
		t.Fatalf("%d of %d concurrent approvals were persisted", approved, plans)
	}
}

func TestPlanStoreUnavailableStates(t *testing.T) {
	var nilStore *PlanStore
	if _, err := nilStore.Create("Ziel", validTestPlanMarkdown("Nil")); !errors.Is(err, ErrPlanStoreUnavailable) {
		t.Fatalf("nil store Create = %v", err)
	}
	if _, err := nilStore.List(10); !errors.Is(err, ErrPlanStoreUnavailable) {
		t.Fatalf("nil store List = %v", err)
	}
	empty := NewPlanStore("")
	if err := empty.Fault(); !errors.Is(err, ErrPlanStoreUnavailable) {
		t.Fatalf("empty path fault = %v", err)
	}
	if _, _, err := empty.Get("plan-aaaaaaaaaa"); !errors.Is(err, ErrPlanStoreUnavailable) {
		t.Fatalf("empty path Get = %v", err)
	}
	if _, err := empty.Reject("plan-aaaaaaaaaa", "egal"); !errors.Is(err, ErrPlanStoreUnavailable) {
		t.Fatalf("empty path Reject = %v", err)
	}
}

func TestDefaultPlanStorePathIsInsideWorkspace(t *testing.T) {
	path := DefaultPlanStorePath()
	if filepath.Dir(path) != filepath.Clean(security.WorkspaceDir) {
		t.Fatalf("default plan store %q is not inside the operator workspace %q", path, security.WorkspaceDir)
	}
	if filepath.Base(path) != "agent_plans.json" || filepath.Clean(path) != path {
		t.Fatalf("default plan store path is not the single canonical spelling: %q", path)
	}
}

func timePtr(value time.Time) *time.Time { return &value }

// itoaPlan is a tiny decimal formatter for deterministic test labels.
func itoaPlan(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 8)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
