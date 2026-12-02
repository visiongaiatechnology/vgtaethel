package agent

// STATUS: DIAMANT VGT SUPREME
//
// Tests for the durable plan store. They cover the lifecycle (create, approve,
// reject), the bounds, expiry, reload, atomic write and — most importantly — that
// a corrupt document fails closed instead of being silently overwritten.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func validTestPlanMarkdown(title string) string {
	return "# " + title + "\n\n" +
		"## Ziel\n\n" +
		"Das Ziel dieses Plans ist die nachvollziehbare Umsetzung der Operator-Anforderung.\n\n" +
		"## Schritte\n\n" +
		"1. Ausgangslage und vorhandene Belege pruefen.\n" +
		"2. Die geplante Aenderung in kleinen, pruefbaren Schritten umsetzen.\n" +
		"3. Das Ergebnis verifizieren und dem Operator berichten.\n"
}

func newTestPlanStore(t *testing.T) (*PlanStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent_plans.json")
	store := NewPlanStore(path)
	if err := store.Fault(); err != nil {
		t.Fatalf("fresh plan store has a fault: %v", err)
	}
	return store, path
}

func createTestPlan(t *testing.T, store *PlanStore, title string) Plan {
	t.Helper()
	plan, err := store.Create("Ziel fuer "+title, validTestPlanMarkdown(title))
	if err != nil {
		t.Fatalf("create plan %q: %v", title, err)
	}
	return plan
}

func planStoreCount(store *PlanStore) int {
	store.mu.Lock()
	defer store.mu.Unlock()
	return len(store.plans)
}

func TestPlanStoreLifecycleAndPersistence(t *testing.T) {
	store, path := newTestPlanStore(t)
	plan := createTestPlan(t, store, "Lebenszyklus")

	if !strings.HasPrefix(plan.ID, "plan-") {
		t.Fatalf("plan id %q does not carry the plan- prefix", plan.ID)
	}
	if plan.Status != PlanStatusPending {
		t.Fatalf("new plan status = %q, want pending", plan.Status)
	}
	if plan.ReviewedAt != nil {
		t.Fatal("a pending plan must not have a review timestamp")
	}

	// The document must exist, be valid JSON, carry the schema version and be
	// private to the operator account.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("plan document missing: %v", err)
	}
	var document planStoreDocument
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatalf("plan document is not valid JSON: %v", err)
	}
	if document.SchemaVersion != PlanStoreSchemaVersion {
		t.Fatalf("schema version = %d, want %d", document.SchemaVersion, PlanStoreSchemaVersion)
	}
	if len(document.Plans) != 1 || document.Plans[0].ID != plan.ID {
		t.Fatalf("persisted plans = %+v", document.Plans)
	}
	if runtime.GOOS != "windows" {
		info, statErr := os.Stat(path)
		if statErr != nil {
			t.Fatal(statErr)
		}
		if permission := info.Mode().Perm(); permission != planStoreFileMode {
			t.Fatalf("plan document mode = %o, want %o", permission, planStoreFileMode)
		}
	}

	// Reload from the persisted document: the decision survives a restart.
	reloaded := NewPlanStore(path)
	if err := reloaded.Fault(); err != nil {
		t.Fatalf("reloaded store has a fault: %v", err)
	}
	got, found, err := reloaded.Get(plan.ID)
	if err != nil || !found {
		t.Fatalf("reloaded get: found=%v err=%v", found, err)
	}
	if got.Objective != plan.Objective || got.PlanMarkdown != plan.PlanMarkdown {
		t.Fatal("reloaded plan does not match the proposal")
	}

	approved, err := reloaded.Approve(plan.ID)
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if approved.Status != PlanStatusApproved || approved.ReviewedAt == nil {
		t.Fatalf("approved plan = %+v", approved)
	}
	second := NewPlanStore(path)
	persisted, found, err := second.Get(plan.ID)
	if err != nil || !found {
		t.Fatalf("get after approve: found=%v err=%v", found, err)
	}
	if persisted.Status != PlanStatusApproved {
		t.Fatalf("approval did not survive reload: %q", persisted.Status)
	}
}

func TestPlanStoreRejectAndTransitionGuards(t *testing.T) {
	store, _ := newTestPlanStore(t)
	first := createTestPlan(t, store, "Ablehnung")
	rejected, err := store.Reject(first.ID, "Bitte die Schritte kleiner schneiden.")
	if err != nil {
		t.Fatalf("reject: %v", err)
	}
	if rejected.Status != PlanStatusRejected || rejected.RejectionReason == "" || rejected.ReviewedAt == nil {
		t.Fatalf("rejected plan = %+v", rejected)
	}
	if _, err := store.Approve(first.ID); !errors.Is(err, ErrPlanNotPending) {
		t.Fatalf("approving a rejected plan = %v, want ErrPlanNotPending", err)
	}
	if _, err := store.Reject(first.ID, "nochmal"); !errors.Is(err, ErrPlanNotPending) {
		t.Fatalf("rejecting a rejected plan = %v, want ErrPlanNotPending", err)
	}

	second := createTestPlan(t, store, "Freigabe")
	if _, err := store.Approve(second.ID); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if _, err := store.Approve(second.ID); !errors.Is(err, ErrPlanNotPending) {
		t.Fatalf("approving an approved plan = %v, want ErrPlanNotPending", err)
	}
	if _, err := store.Reject(second.ID, "zu spaet"); !errors.Is(err, ErrPlanNotPending) {
		t.Fatalf("rejecting an approved plan = %v, want ErrPlanNotPending", err)
	}
	if _, err := store.Reject(second.ID, ""); !errors.Is(err, ErrPlanInvalidRejection) {
		t.Fatalf("empty rejection reason = %v, want ErrPlanInvalidRejection", err)
	}
	if _, err := store.Approve("plan-does-not-exist"); !errors.Is(err, ErrPlanNotFound) {
		t.Fatalf("unknown plan approve = %v, want ErrPlanNotFound", err)
	}
	if _, err := store.Approve("../escape"); !errors.Is(err, ErrPlanInvalidID) {
		t.Fatalf("malformed plan id = %v, want ErrPlanInvalidID", err)
	}
}

func TestPlanStoreProposalValidationBounds(t *testing.T) {
	store, path := newTestPlanStore(t)
	tooLongObjective := strings.Repeat("a", PlanObjectiveMaxChars+1)
	tooLongMarkdown := "# Titel\n\n" + strings.Repeat("x", PlanMarkdownMaxChars)
	shortMarkdown := "# Kurz\n\nzu wenig."
	cases := []struct {
		name      string
		objective string
		markdown  string
		want      error
	}{
		{"empty objective", "   ", validTestPlanMarkdown("X"), ErrPlanInvalidObjective},
		{"objective too long", tooLongObjective, validTestPlanMarkdown("X"), ErrPlanInvalidObjective},
		{"objective NUL", "Ziel\x00", validTestPlanMarkdown("X"), ErrPlanInvalidObjective},
		{"objective control char", "Ziel\x07", validTestPlanMarkdown("X"), ErrPlanInvalidObjective},
		{"no heading", "Ziel", strings.Repeat("Nur Text ohne Ueberschrift. ", 10), ErrPlanInvalidMarkdown},
		{"markdown too short", "Ziel", shortMarkdown, ErrPlanInvalidMarkdown},
		{"markdown too long", "Ziel", tooLongMarkdown, ErrPlanInvalidMarkdown},
		{"markdown NUL", "Ziel", "# Titel\n\n" + strings.Repeat("x", 200) + "\x00", ErrPlanInvalidMarkdown},
		{"markdown DEL", "Ziel", "# Titel\n\n" + strings.Repeat("x", 200) + "\u007f", ErrPlanInvalidMarkdown},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := store.Create(testCase.objective, testCase.markdown); !errors.Is(err, testCase.want) {
				t.Fatalf("Create error = %v, want %v", err, testCase.want)
			}
			if planStoreCount(store) != 0 {
				t.Fatal("a rejected proposal was persisted")
			}
		})
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("rejected proposals created a plan document")
	}

	// Boundary acceptance: a 500-character objective and a plan that mentions
	// paths are ordinary text, not traversal.
	objective := strings.Repeat("o", PlanObjectiveMaxChars)
	markdown := validTestPlanMarkdown("Pfad") + "\nPfad: C:\\Windows\\System32 und ../relativ/und /etc/passwd\n"
	plan, err := store.Create(objective, markdown)
	if err != nil {
		t.Fatalf("boundary proposal was rejected: %v", err)
	}
	if got := len([]rune(plan.Objective)); got != PlanObjectiveMaxChars {
		t.Fatalf("objective rune length = %d", got)
	}
	if _, err := store.Create("Ziel", "# Titel\n\n"+strings.Repeat("x", 120)+"\tTab erlaubt\n"); err != nil {
		t.Fatalf("tab character in markdown was rejected: %v", err)
	}
}

func TestPlanStoreCorruptDocumentFailsClosed(t *testing.T) {
	validPlan := Plan{
		ID:           "plan-aaaaaaaaaa",
		Objective:    "Ziel",
		PlanMarkdown: validTestPlanMarkdown("Korrupt"),
		Status:       PlanStatusPending,
		CreatedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	}
	document := func(plans ...Plan) []byte {
		encoded, err := json.Marshal(planStoreDocument{SchemaVersion: PlanStoreSchemaVersion, Plans: plans})
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	cases := []struct {
		name string
		data []byte
	}{
		{"invalid json", []byte("{not json")},
		{"empty file", []byte("")},
		{"wrong schema version", []byte(`{"schema_version":99,"plans":[]}`)},
		{"missing schema version", []byte(`{"plans":[]}`)},
		{"duplicate ids", document(validPlan, validPlan)},
		{"unknown status", func() []byte {
			broken := validPlan
			broken.Status = "draft"
			return document(broken)
		}()},
		{"pending with review timestamp", func() []byte {
			broken := validPlan
			broken.ReviewedAt = timePtr(time.Now().UTC())
			return document(broken)
		}()},
		{"approved without review timestamp", func() []byte {
			broken := validPlan
			broken.Status = PlanStatusApproved
			return document(broken)
		}()},
		{"rejected without reason", func() []byte {
			broken := validPlan
			broken.Status = PlanStatusRejected
			broken.ReviewedAt = timePtr(time.Now().UTC())
			return document(broken)
		}()},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "agent_plans.json")
			if err := os.WriteFile(path, testCase.data, planStoreFileMode); err != nil {
				t.Fatal(err)
			}
			store := NewPlanStore(path)
			if err := store.Fault(); !errors.Is(err, ErrPlanStoreCorrupt) {
				t.Fatalf("fault = %v, want ErrPlanStoreCorrupt", err)
			}
			if _, err := store.Create("Ziel", validTestPlanMarkdown("Neu")); !errors.Is(err, ErrPlanStoreCorrupt) {
				t.Fatalf("Create on a corrupt store = %v, want ErrPlanStoreCorrupt", err)
			}
			if _, _, err := store.Get(validPlan.ID); !errors.Is(err, ErrPlanStoreCorrupt) {
				t.Fatalf("Get on a corrupt store = %v, want ErrPlanStoreCorrupt", err)
			}
			if _, err := store.Approve(validPlan.ID); !errors.Is(err, ErrPlanStoreCorrupt) {
				t.Fatalf("Approve on a corrupt store = %v, want ErrPlanStoreCorrupt", err)
			}
			after, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(after) != string(testCase.data) {
				t.Fatal("a corrupt document was modified; the store must refuse to overwrite it")
			}
		})
	}
}

func TestPlanStorePrunesReviewedPlansButNeverPending(t *testing.T) {
	store, _ := newTestPlanStore(t)
	// Fill the store with pending proposals: there is no room and nothing may be
	// discarded silently.
	for index := 0; index < PlanStoreMaxPlans; index++ {
		createTestPlan(t, store, "Pending "+itoaPlan(index))
	}
	if got := planStoreCount(store); got != PlanStoreMaxPlans {
		t.Fatalf("store holds %d plans, want %d", got, PlanStoreMaxPlans)
	}
	if _, err := store.Create("Ziel", validTestPlanMarkdown("Ueberlauf")); !errors.Is(err, ErrPlanStoreFull) {
		t.Fatalf("full pending store = %v, want ErrPlanStoreFull", err)
	}
	if got := planStoreCount(store); got != PlanStoreMaxPlans {
		t.Fatalf("full store changed size to %d", got)
	}

	// Once a reviewed plan exists it becomes the pruning candidate; the newest
	// proposal then fits.
	approved, err := store.Approve(store.plans[0].ID)
	if err != nil {
		t.Fatalf("approve oldest: %v", err)
	}
	created := createTestPlan(t, store, "Nach Freigabe")
	if got := planStoreCount(store); got != PlanStoreMaxPlans {
		t.Fatalf("store holds %d plans after pruning, want %d", got, PlanStoreMaxPlans)
	}
	if _, found, getErr := store.Get(approved.ID); getErr != nil {
		t.Fatal(getErr)
	} else if found {
		t.Fatal("the reviewed plan was not pruned as the oldest removable record")
	}
	if _, found, getErr := store.Get(created.ID); getErr != nil || !found {
		t.Fatalf("the newest plan is missing after pruning: found=%v err=%v", found, getErr)
	}
}

func TestPlanStoreExpiredProposalCannotBeReviewed(t *testing.T) {
	store, _ := newTestPlanStore(t)
	created := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return created }
	plan := createTestPlan(t, store, "Ablauf")

	store.now = func() time.Time { return created.Add(PlanMaxAge + time.Minute) }
	got, found, err := store.Get(plan.ID)
	if err != nil || !found {
		t.Fatalf("get expired plan: found=%v err=%v", found, err)
	}
	if got.Status != PlanStatusExpired {
		t.Fatalf("stale pending plan reported as %q, want expired", got.Status)
	}
	if _, err := store.Approve(plan.ID); !errors.Is(err, ErrPlanExpired) {
		t.Fatalf("approve expired = %v, want ErrPlanExpired", err)
	}
	if _, err := store.Reject(plan.ID, "zu spaet"); !errors.Is(err, ErrPlanExpired) {
		t.Fatalf("reject expired = %v, want ErrPlanExpired", err)
	}
	listed, err := store.List(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Status != PlanStatusExpired {
		t.Fatalf("list of expired plan = %+v", listed)
	}
	persistedRaw, readErr := os.ReadFile(store.path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	var document planStoreDocument
	if err := json.Unmarshal(persistedRaw, &document); err != nil {
		t.Fatal(err)
	}
	if len(document.Plans) != 1 || document.Plans[0].Status != PlanStatusPending {
		t.Fatalf("expiry must be derived, not persisted: stored document %+v", document.Plans)
	}
	// The normal approve path is still refused for the stale proposal.
	if _, err := NewPlanStore(store.path).Approve(plan.ID); err == nil {
		t.Fatal("a reloaded expired proposal was approved")
	}
}

func TestPlanStoreIDAllocationRetriesAndFailsClosed(t *testing.T) {
	store, _ := newTestPlanStore(t)
	ids := []string{"plan-aaaaaaaaaa", "plan-aaaaaaaaaa", "plan-bbbbbbbbbb"}
	store.newID = func() (string, error) {
		if len(ids) == 0 {
			return "", errors.New("no deterministic id left")
		}
		next := ids[0]
		ids = ids[1:]
		return next, nil
	}
	first := createTestPlan(t, store, "ID A")
	second := createTestPlan(t, store, "ID B")
	if first.ID != "plan-aaaaaaaaaa" || second.ID != "plan-bbbbbbbbbb" {
		t.Fatalf("duplicate id was not retried: %q then %q", first.ID, second.ID)
	}

	store.newID = func() (string, error) { return second.ID, nil }
	if _, err := store.Create("Ziel", validTestPlanMarkdown("Kollision")); !errors.Is(err, ErrPlanIDExhausted) {
		t.Fatalf("exhausted id allocation = %v, want ErrPlanIDExhausted", err)
	}
}

func TestPlanStoreAtomicWriteLeavesNoTemporaryFiles(t *testing.T) {
	store, path := newTestPlanStore(t)
	createTestPlan(t, store, "Atomar A")
	createTestPlan(t, store, "Atomar B")
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp") {
			t.Fatalf("temporary file left behind: %s", entry.Name())
		}
	}

	// A commit that cannot be renamed into place must fault the store: a durable
	// store that cannot write may not keep changes it would lose on restart.
	store2, path2 := newTestPlanStore(t)
	createTestPlan(t, store2, "Vor dem Fehler")
	if err := os.Remove(path2); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path2, planStoreDirMode); err != nil {
		t.Fatal(err)
	}
	if _, err := store2.Create("Ziel", validTestPlanMarkdown("Fehlschlag")); err == nil {
		t.Fatal("Create succeeded although the commit destination is a directory")
	}
	if store2.Fault() == nil {
		t.Fatal("a failed commit did not fault the store")
	}
	if _, err := store2.Create("Ziel", validTestPlanMarkdown("Nochmal")); err == nil {
		t.Fatal("a faulted store accepted another write")
	}
}
