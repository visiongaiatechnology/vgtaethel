package agent

// STATUS: DIAMANT VGT SUPREME
//
// PLAN-MODE STORE — the durable half of reviewed planning.
//
// A plan is an agent-proposed, operator-reviewed execution proposal. The model
// writes it with the `plan_propose` tool, the operator sees it in the Plan-Review
// surface, and only then can it be approved or rejected. The store is the record
// of that decision, not the decision itself:
//
//   - pending  : proposed, awaiting operator review
//   - approved : operator released the plan for execution
//   - rejected : operator asked the agent to keep planning, with a reason
//   - expired  : the proposal outlived its review window and may no longer be
//                approved; a stale plan must not be released against a context
//                that no longer exists
//
// Persistence is a single JSON document per workspace, written atomically
// (temp file in the target directory, fsync, rename, 0600) so a crash cannot
// leave a half-written file behind. The document carries a schema version and
// the plan count is bounded; a file that cannot be read is treated as a fault
// and every write is refused rather than silently overwritten. Plan markdown is
// operator-visible text, never executable, so it is stored as plain JSON and the
// frontend renders it with DOM text nodes only.

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go-aethel/security"
)

// PlanStore persists plans atomically in one JSON document.
//
// Locking discipline (verified by lock_io_test.go): s.mu guards the in-memory
// state only. Snapshots are encoded and written after the state lock is released;
// s.persistMu is a write-serialisation mutex, so concurrent writers cannot
// interleave, and a stale snapshot is skipped instead of overwriting a newer one.
// A failed write marks the store faulted: it never keeps accepting mutations it
// cannot persist.
type PlanStore struct {
	mu        sync.Mutex
	persistMu sync.Mutex
	path      string
	plans     []Plan
	fault     error
	now       func() time.Time
	newID     func() (string, error)
	// revision counts in-memory mutations; persistedRevision records what is
	// durable. Both are guarded by mu.
	revision          uint64
	persistedRevision uint64
}

type planStoreDocument struct {
	SchemaVersion int    `json:"schema_version"`
	Plans         []Plan `json:"plans"`
}

// DefaultPlanStorePath is the one spelling of the store location. It lives in the
// operator workspace beside the other durable agent records (single location, one
// spelling — see AGENTS.md rule 5).
func DefaultPlanStorePath() string {
	return filepath.Join(security.WorkspaceDir, "agent_plans.json")
}

// NewPlanStore creates the store and loads the existing document. A load failure
// is remembered as a fault: the store then refuses every operation instead of
// presenting an empty history and overwriting the unreadable file on the next
// write. Callers that want to log the reason call Fault().
func NewPlanStore(path string) *PlanStore {
	store := &PlanStore{
		path:  path,
		now:   time.Now,
		newID: generatePlanID,
	}
	_ = store.Load()
	return store
}

// Fault reports why the store is unusable, or nil when it loaded cleanly.
func (s *PlanStore) Fault() error {
	if s == nil {
		return ErrPlanStoreUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fault
}

// Load re-reads the document from disk. It is used at startup; all operations
// check the remembered fault, so a corrupt file can never be silently replaced.
// The file is read outside the state lock; only the resulting price of state is
// swapped under it.
func (s *PlanStore) Load() error {
	if s == nil {
		return ErrPlanStoreUnavailable
	}
	plans, loadErr := loadPlanDocument(s.path)
	if loadErr != nil {
		s.mu.Lock()
		s.plans = nil
		s.fault = loadErr
		s.mu.Unlock()
		return loadErr
	}
	s.mu.Lock()
	s.plans = plans
	s.fault = nil
	trimmed := len(s.plans) > PlanStoreMaxPlans
	var snapshot []Plan
	var revision uint64
	if trimmed {
		// A document written by a broken/older writer must still be bounded. Keep
		// the newest records and persist the trimmed document; if that write fails
		// the store is considered corrupt and refuses all further writes.
		s.plans = append([]Plan(nil), s.plans[len(s.plans)-PlanStoreMaxPlans:]...)
		snapshot, revision = s.snapshotLocked()
	} else {
		s.persistedRevision = s.revision
	}
	s.mu.Unlock()
	if !trimmed {
		return nil
	}
	if persistErr := s.persist(snapshot, revision); persistErr != nil {
		wrapped := fmt.Errorf("%w: could not bound the oversized document: %v", ErrPlanStoreCorrupt, persistErr)
		s.mu.Lock()
		s.plans = nil
		s.fault = wrapped
		s.mu.Unlock()
		return wrapped
	}
	return nil
}

// Create validates and persists a new pending plan.
func (s *PlanStore) Create(objective, planMarkdown string) (Plan, error) {
	if s == nil {
		return Plan{}, ErrPlanStoreUnavailable
	}
	if err := ValidatePlanProposal(objective, planMarkdown); err != nil {
		return Plan{}, err
	}
	s.mu.Lock()
	if err := s.readyLocked(); err != nil {
		s.mu.Unlock()
		return Plan{}, err
	}
	id, err := s.allocateIDLocked()
	if err != nil {
		s.mu.Unlock()
		return Plan{}, err
	}
	if err := s.makeRoomLocked(1); err != nil {
		s.mu.Unlock()
		return Plan{}, err
	}
	now := s.now().UTC()
	plan := Plan{
		ID:           id,
		Objective:    strings.TrimSpace(objective),
		PlanMarkdown: planMarkdown,
		Status:       PlanStatusPending,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	s.plans = append(s.plans, plan)
	snapshot, revision := s.snapshotLocked()
	s.mu.Unlock()
	if err := s.persist(snapshot, revision); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

// Get returns one plan with its effective status (a stale pending plan is
// reported as expired without rewriting the document).
func (s *PlanStore) Get(id string) (Plan, bool, error) {
	if s == nil {
		return Plan{}, false, ErrPlanStoreUnavailable
	}
	if err := validatePlanID(id); err != nil {
		return Plan{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.readyLocked(); err != nil {
		return Plan{}, false, err
	}
	for _, plan := range s.plans {
		if plan.ID == id {
			return s.effectivePlanLocked(plan), true, nil
		}
	}
	return Plan{}, false, nil
}

// List returns up to limit plans, newest first, with effective statuses.
func (s *PlanStore) List(limit int) ([]Plan, error) {
	if s == nil {
		return nil, ErrPlanStoreUnavailable
	}
	if limit <= 0 {
		limit = PlanStoreDefaultListLimit
	}
	if limit > PlanStoreMaxListLimit {
		limit = PlanStoreMaxListLimit
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.readyLocked(); err != nil {
		return nil, err
	}
	ordered := append([]Plan(nil), s.plans...)
	sortPlansNewestFirst(ordered)
	if len(ordered) > limit {
		ordered = ordered[:limit]
	}
	for index := range ordered {
		ordered[index] = s.effectivePlanLocked(ordered[index])
	}
	return ordered, nil
}

// Approve releases a pending plan for execution. Only a pending, unexpired plan
// can be approved; approving twice is a decision conflict, not a no-op.
func (s *PlanStore) Approve(id string) (Plan, error) {
	if s == nil {
		return Plan{}, ErrPlanStoreUnavailable
	}
	if err := validatePlanID(id); err != nil {
		return Plan{}, err
	}
	s.mu.Lock()
	if err := s.readyLocked(); err != nil {
		s.mu.Unlock()
		return Plan{}, err
	}
	index := s.indexLocked(id)
	if index < 0 {
		s.mu.Unlock()
		return Plan{}, ErrPlanNotFound
	}
	plan := s.plans[index]
	if err := s.reviewableLocked(plan); err != nil {
		s.mu.Unlock()
		return Plan{}, err
	}
	now := s.now().UTC()
	s.plans[index].Status = PlanStatusApproved
	s.plans[index].UpdatedAt = now
	s.plans[index].ReviewedAt = &now
	s.plans[index].RejectionReason = ""
	updated := s.plans[index]
	snapshot, revision := s.snapshotLocked()
	s.mu.Unlock()
	if err := s.persist(snapshot, revision); err != nil {
		return Plan{}, err
	}
	return updated, nil
}

// Reject records "keep planning" with the operator's reason.
func (s *PlanStore) Reject(id, reason string) (Plan, error) {
	if s == nil {
		return Plan{}, ErrPlanStoreUnavailable
	}
	if err := validatePlanID(id); err != nil {
		return Plan{}, err
	}
	if err := ValidatePlanRejectionReason(reason); err != nil {
		return Plan{}, err
	}
	s.mu.Lock()
	if err := s.readyLocked(); err != nil {
		s.mu.Unlock()
		return Plan{}, err
	}
	index := s.indexLocked(id)
	if index < 0 {
		s.mu.Unlock()
		return Plan{}, ErrPlanNotFound
	}
	plan := s.plans[index]
	if err := s.reviewableLocked(plan); err != nil {
		s.mu.Unlock()
		return Plan{}, err
	}
	now := s.now().UTC()
	s.plans[index].Status = PlanStatusRejected
	s.plans[index].UpdatedAt = now
	s.plans[index].ReviewedAt = &now
	s.plans[index].RejectionReason = strings.TrimSpace(reason)
	updated := s.plans[index]
	snapshot, revision := s.snapshotLocked()
	s.mu.Unlock()
	if err := s.persist(snapshot, revision); err != nil {
		return Plan{}, err
	}
	return updated, nil
}

func (s *PlanStore) readyLocked() error {
	if s.fault != nil {
		return s.fault
	}
	if strings.TrimSpace(s.path) == "" {
		return ErrPlanStoreUnavailable
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.newID == nil {
		s.newID = generatePlanID
	}
	return nil
}

func (s *PlanStore) reviewableLocked(plan Plan) error {
	if plan.Status != PlanStatusPending {
		return fmt.Errorf("%w: status is %s", ErrPlanNotPending, plan.Status)
	}
	if s.expiredLocked(plan) {
		return fmt.Errorf("%w: created %s", ErrPlanExpired, plan.CreatedAt.Format(time.RFC3339))
	}
	return nil
}

func (s *PlanStore) expiredLocked(plan Plan) bool {
	return plan.Status == PlanStatusPending &&
		!plan.CreatedAt.IsZero() &&
		s.now().UTC().Sub(plan.CreatedAt) > PlanMaxAge
}

func (s *PlanStore) effectivePlanLocked(plan Plan) Plan {
	if s.expiredLocked(plan) {
		plan.Status = PlanStatusExpired
	}
	return plan
}

func (s *PlanStore) indexLocked(id string) int {
	for index := range s.plans {
		if s.plans[index].ID == id {
			return index
		}
	}
	return -1
}

func (s *PlanStore) idExistsLocked(id string) bool {
	return s.indexLocked(id) >= 0
}

// makeRoomLocked prunes reviewed/expired plans, oldest first, so the document
// stays bounded. Pending plans are never pruned silently: if the store is full of
// unreviewed proposals, the new proposal is refused and the operator decides.
func (s *PlanStore) makeRoomLocked(needed int) error {
	for len(s.plans)+needed > PlanStoreMaxPlans {
		removable := -1
		for index, plan := range s.plans {
			if s.effectivePlanLocked(plan).Status != PlanStatusPending {
				removable = index
				break
			}
		}
		if removable < 0 {
			return fmt.Errorf("%w: %d plans are awaiting review", ErrPlanStoreFull, len(s.plans))
		}
		s.plans = append(s.plans[:removable], s.plans[removable+1:]...)
	}
	return nil
}

func (s *PlanStore) allocateIDLocked() (string, error) {
	for attempt := 0; attempt < planIDAttempts; attempt++ {
		id, err := s.newID()
		if err != nil {
			return "", fmt.Errorf("plan id generation failed: %w", err)
		}
		if err := validatePlanID(id); err != nil {
			return "", err
		}
		if !s.idExistsLocked(id) {
			return id, nil
		}
	}
	return "", ErrPlanIDExhausted
}

// snapshotLocked bumps the revision and returns an immutable copy of the state.
// It must be called with mu held; the caller releases mu before persisting.
func (s *PlanStore) snapshotLocked() ([]Plan, uint64) {
	s.revision++
	return append([]Plan(nil), s.plans...), s.revision
}

// persist writes one snapshot outside the state lock. persistMu serialises
// writers; a snapshot older than the durable revision is skipped so a slow writer
// cannot overwrite a newer decision. A write failure faults the store, because a
// durable store that cannot write must refuse further changes instead of keeping
// state the operator would lose on restart.
func (s *PlanStore) persist(snapshot []Plan, revision uint64) error {
	s.persistMu.Lock()
	defer s.persistMu.Unlock()

	s.mu.Lock()
	if s.fault != nil {
		fault := s.fault
		s.mu.Unlock()
		return fault
	}
	if s.persistedRevision >= revision {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()

	data, err := encodePlanDocument(snapshot)
	if err != nil {
		s.fail(err)
		return err
	}
	if err := writePlanDocument(s.path, data); err != nil {
		s.fail(err)
		return err
	}
	s.mu.Lock()
	if revision > s.persistedRevision {
		s.persistedRevision = revision
	}
	s.mu.Unlock()
	return nil
}

func (s *PlanStore) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault == nil {
		s.fault = err
	}
}
