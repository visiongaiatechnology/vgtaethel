package agent

// STATUS: DIAMANT VGT SUPREME
//
// ═══════════════════════════════════════════════════════════════════════════
// TEAM COORDINATION
// ═══════════════════════════════════════════════════════════════════════════
//
// Bounded delegation already exists: one parent hands one self-contained
// sub-objective to one child with its own narrower profile, budget, turn limit and
// durable run, and receives a verified report. That mechanism is correct and this
// file does not replace it.
//
// What it lacked is everything that makes more than one worker usable at once:
// a stable name to refer to a worker by, a way for the parent to talk to a worker
// after it started, a way for workers to talk to each other, a shared board so two
// workers do not claim the same task, a way to wait without blocking a goroutine
// forever, an interrupt that is not the same as a cancel, and a disposal path that
// does not leave an orphan running.
//
// EVERY EXISTING LIMIT STILL APPLIES. The closed profile set, the single delegation
// level, the child ceiling, the per-child budget and the wall-clock timeout are all
// enforced by the delegation path, not here. This layer adds naming, messaging,
// ownership and lifecycle on top; it is not a way around them.
//
// The details that matter, and why:
//
//   - A message identity is the hash of its content and endpoints. Sending the same
//     message twice therefore produces the same id, so deduplication is a property
//     of the identity rather than a table of things already seen. A retry after a
//     timeout cannot double-deliver.
//   - The board is revision-checked. Two workers claiming the same task is the
//     failure this prevents, so an update that names a stale revision is rejected
//     instead of silently overwriting the other worker's claim.
//   - Waiting is context-aware. The previous delegation blocked on a bare channel
//     select with no cancellation path, so a cancelled parent left its child
//     running. Wait observes the context and disposes on the way out.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ── bounds ─────────────────────────────────────────────────────────────────
//
// Every collection here is fed by delegated work, so every one of them is bounded.
// An unbounded teammate list or mailbox is a memory leak that a misbehaving child
// can drive on its own.
const (
	maxTeammates        = 16
	maxMailboxMessages  = 512
	maxMessageBodyRunes = 8000
	maxBoardTasks       = 256
	maxTaskDependencies = 32
	maxTeammateNameLen  = 48
	// maxPendingPerRecipient bounds one worker inbox, so a single noisy sender cannot
	// starve the others.
	maxPendingPerRecipient = 64
	teamStateVersion       = 1
)

// TeammateStatus is the lifecycle state of a named worker.
type TeammateStatus string

const (
	TeammateSpawning  TeammateStatus = "spawning"
	TeammateActive    TeammateStatus = "active"
	TeammateWaiting   TeammateStatus = "waiting"
	TeammatePaused    TeammateStatus = "paused"
	TeammateCompleted TeammateStatus = "completed"
	TeammateFailed    TeammateStatus = "failed"
	TeammateCancelled TeammateStatus = "cancelled"
	TeammateDisposed  TeammateStatus = "disposed"
)

// terminalTeammateStatuses are the states after which no further work happens.
var terminalTeammateStatuses = map[TeammateStatus]bool{
	TeammateCompleted: true,
	TeammateFailed:    true,
	TeammateCancelled: true,
	TeammateDisposed:  true,
}

// Teammate is a named worker bound to exactly one durable run.
//
// The name is stable and operator-readable; the run id is the durable identity. Both
// are kept because they answer different questions: the name is what a person types,
// the run id is what survives a restart.
type Teammate struct {
	Name      string         `json:"name"`
	ProfileID string         `json:"profile_id"`
	RunID     string         `json:"run_id"`
	Status    TeammateStatus `json:"status"`
	// ParentName is the teammate that spawned this one, or empty for a lead-spawned
	// worker. It exists so the tree can be rendered without walking the run engine.
	ParentName string    `json:"parent_name,omitempty"`
	SpawnedAt  time.Time `json:"spawned_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	// InterruptRequested is cooperative. A running child cannot be safely killed
	// mid-tool, so the request is recorded and the child observes it at its next
	// step boundary. Cancel remains the hard stop.
	InterruptRequested bool   `json:"interrupt_requested,omitempty"`
	InterruptReason    string `json:"interrupt_reason,omitempty"`
	// LastError carries the failure reason for a failed teammate so a status view does
	// not have to open the run to explain itself.
	LastError string `json:"last_error,omitempty"`
}

// TeamMessage is one mailbox entry.
type TeamMessage struct {
	// ID is content-addressed: sha256 of from|to|topic|body. Identical sends collapse.
	ID        string    `json:"id"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	Topic     string    `json:"topic,omitempty"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	// DeliveredAt is set when the recipient first read it. A message is delivered
	// once per recipient even if it is sent repeatedly.
	DeliveredAt *time.Time `json:"delivered_at,omitempty"`
	AckedAt     *time.Time `json:"acked_at,omitempty"`
}

// BoardTaskStatus is the state of one board entry.
type BoardTaskStatus string

const (
	BoardOpen       BoardTaskStatus = "open"
	BoardClaimed    BoardTaskStatus = "claimed"
	BoardInProgress BoardTaskStatus = "in_progress"
	BoardBlocked    BoardTaskStatus = "blocked"
	BoardDone       BoardTaskStatus = "done"
	BoardAbandoned  BoardTaskStatus = "abandoned"
)

// terminalBoardStatuses are the board states after which a task needs no further work.
var terminalBoardStatuses = map[BoardTaskStatus]bool{
	BoardDone:      true,
	BoardAbandoned: true,
}

// BoardTask is one unit of shared work.
//
// Revision is the concurrency control. A writer names the revision it read; a
// mismatch means somebody else changed the task first, and the write is rejected
// rather than clobbering the other worker.
type BoardTask struct {
	ID       string          `json:"id"`
	Title    string          `json:"title"`
	Owner    string          `json:"owner,omitempty"`
	Status   BoardTaskStatus `json:"status"`
	Revision int             `json:"revision"`
	// DependsOn lists task ids that must be done before this one may be claimed.
	DependsOn []string  `json:"depends_on,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Result is the short outcome recorded on completion.
	Result string `json:"result,omitempty"`
}

// Errors a caller is expected to distinguish.
var (
	ErrTeammateExists    = errors.New("team: a teammate with that name already exists")
	ErrTeammateUnknown   = errors.New("team: no such teammate")
	ErrTeammateLimit     = errors.New("team: teammate ceiling reached")
	ErrMailboxFull       = errors.New("team: mailbox ceiling reached")
	ErrTaskUnknown       = errors.New("team: no such task")
	ErrTaskLimit         = errors.New("team: task ceiling reached")
	ErrRevisionConflict  = errors.New("team: the task changed since it was read")
	ErrTaskBlocked       = errors.New("team: the task has unfinished dependencies")
	ErrTaskClaimed       = errors.New("team: the task is already owned by another teammate")
	ErrNameInvalid       = errors.New("team: the name is not usable")
	ErrMessageTooLarge   = errors.New("team: the message exceeds the size ceiling")
	ErrLeadOnlySpawn     = errors.New("team: only the lead may spawn a teammate")
	ErrTeammateDisposed  = errors.New("team: the teammate has been disposed")
	ErrInterruptRejected = errors.New("team: the teammate cannot be interrupted in its current state")
	ErrSelfMessage       = errors.New("team: a member cannot message itself")
	ErrLeadOnlyAction    = errors.New("team: only the lead may perform this action")
	ErrTaskUnauthorized  = errors.New("team: the task requires its owner or the lead")
)

// Team is the coordination state for one parent run.
//
// A zero Team is not usable; construct it with NewTeam. All methods are safe for
// concurrent use because delegated work runs in its own goroutine.
type Team struct {
	mu        sync.Mutex
	leadRunID string
	leadName  string
	teammates map[string]*Teammate
	order     []string
	mailbox   map[string]*TeamMessage
	mailOrder []string
	tasks     map[string]*BoardTask
	taskOrder []string
	// disposed marks the team itself as torn down, so a late message or spawn after
	// disposal fails instead of recreating state nobody will read.
	disposed bool
	// cancelChildren is how disposal reaches the run engine. It is injected rather
	// than imported so this file stays testable without a run engine.
	cancelChildren func(runID string) error
}

// NewTeam creates the coordination state for a lead run.
func NewTeam(leadRunID string, cancelChildren func(runID string) error) *Team {
	return &Team{
		leadRunID:      strings.TrimSpace(leadRunID),
		leadName:       "lead",
		teammates:      make(map[string]*Teammate),
		mailbox:        make(map[string]*TeamMessage),
		tasks:          make(map[string]*BoardTask),
		cancelChildren: cancelChildren,
	}
}

// ── names ──────────────────────────────────────────────────────────────────

// validateTeammateName enforces a whitelist. A name reaches log lines, a JSON file
// and a UI, so it is restricted to what is unambiguous everywhere: lowercase
// letters, digits, underscore and hyphen.
func validateTeammateName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || len([]rune(trimmed)) > maxTeammateNameLen {
		return ErrNameInvalid
	}
	if trimmed == "lead" {
		// The lead is implicit and must not be shadowed by a worker.
		return ErrNameInvalid
	}
	for _, r := range trimmed {
		allowed := unicode.IsLower(r) || unicode.IsDigit(r) || r == '_' || r == '-'
		if !allowed {
			return ErrNameInvalid
		}
	}
	return nil
}

// ── spawn ──────────────────────────────────────────────────────────────────

// SpawnRequest describes a worker the lead wants.
type SpawnRequest struct {
	Name      string
	ProfileID string
	RunID     string
	// RequesterName identifies who is asking. Only the lead may spawn, which is what
	// keeps the delegation tree one level deep regardless of how many teammates exist.
	RequesterName string
}

// Spawn registers a named teammate for an already-created child run.
//
// The run must exist before the teammate does: this layer names work, it does not
// create it. Creation stays with the run engine, which is where the budget, profile
// and turn limits are enforced.
func (t *Team) Spawn(request SpawnRequest) (Teammate, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.disposed {
		return Teammate{}, ErrTeammateDisposed
	}
	// Lead-only spawn. A worker asking for a worker is refused here and again by the
	// delegation depth check in the run engine — two independent guards, because this
	// is the property that keeps fan-out bounded.
	requester := strings.TrimSpace(request.RequesterName)
	if requester != "" && requester != t.leadName {
		return Teammate{}, ErrLeadOnlySpawn
	}
	name := strings.TrimSpace(request.Name)
	if err := validateTeammateName(name); err != nil {
		return Teammate{}, err
	}
	if _, exists := t.teammates[name]; exists {
		return Teammate{}, ErrTeammateExists
	}
	if len(t.teammates) >= maxTeammates {
		return Teammate{}, ErrTeammateLimit
	}
	runID := strings.TrimSpace(request.RunID)
	if runID == "" {
		return Teammate{}, errors.New("team: a teammate needs the run it represents")
	}

	now := time.Now().UTC()
	teammate := &Teammate{
		Name:       name,
		ProfileID:  strings.TrimSpace(request.ProfileID),
		RunID:      runID,
		Status:     TeammateSpawning,
		ParentName: t.leadName,
		SpawnedAt:  now,
		UpdatedAt:  now,
	}
	t.teammates[name] = teammate
	t.order = append(t.order, name)
	return *teammate, nil
}

// SetStatus moves a teammate to a new lifecycle state.
//
// A terminal state is final: a completed worker cannot be quietly returned to
// active, because a status view that can go backwards cannot be trusted.
func (t *Team) SetStatus(name string, status TeammateStatus, detail string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	teammate, exists := t.teammates[strings.TrimSpace(name)]
	if !exists {
		return ErrTeammateUnknown
	}
	if terminalTeammateStatuses[teammate.Status] && status != teammate.Status {
		return fmt.Errorf("team: teammate %q is %s and cannot return to %s", name, teammate.Status, status)
	}
	teammate.Status = status
	teammate.UpdatedAt = time.Now().UTC()
	if detail != "" {
		teammate.LastError = detail
	}
	return nil
}

// ── mailbox ────────────────────────────────────────────────────────────────

// messageID is the content address of a message.
//
// Including the endpoints and the topic means the same body sent to two different
// recipients is two messages, while the same body sent twice to one recipient is
// one. That is the deduplication rule the delivery guarantee rests on.
func messageID(from, to, topic, body string) string {
	sum := sha256.Sum256([]byte(from + "\x00" + to + "\x00" + topic + "\x00" + body))
	return hex.EncodeToString(sum[:16])
}

// Send places a message in the mailbox.
//
// Sending an identical message twice returns the existing entry and reports
// duplicate=true. A retry after a timeout therefore cannot double-deliver, which is
// the whole reason the identity is content-addressed rather than a counter.
func (t *Team) Send(from, to, topic, body string) (TeamMessage, bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.disposed {
		return TeamMessage{}, false, ErrTeammateDisposed
	}
	sender := strings.TrimSpace(from)
	if sender == "" {
		sender = t.leadName
	}
	if sender != t.leadName {
		if _, exists := t.teammates[sender]; !exists {
			return TeamMessage{}, false, ErrTeammateUnknown
		}
	}
	recipient := strings.TrimSpace(to)
	// A worker may address the lead or another worker; both are real addresses now,
	// which is what makes agent-to-agent messaging possible without a separate path.
	if recipient != t.leadName {
		if _, exists := t.teammates[recipient]; !exists {
			return TeamMessage{}, false, ErrTeammateUnknown
		}
	}
	// A member messaging itself is refused rather than quietly stored. A self-addressed
	// message can never be read as new information, and accepting it would let a loop
	// in a worker fill the mailbox with its own output.
	if sender == recipient {
		return TeamMessage{}, false, ErrSelfMessage
	}
	if len([]rune(body)) > maxMessageBodyRunes {
		return TeamMessage{}, false, ErrMessageTooLarge
	}

	id := messageID(sender, recipient, strings.TrimSpace(topic), body)
	if existing, ok := t.mailbox[id]; ok {
		return *existing, true, nil
	}
	// The ceiling is per recipient as well as global. A global cap alone lets one
	// noisy sender consume the whole mailbox and starve every other worker.
	if t.pendingForLocked(recipient) >= maxPendingPerRecipient {
		return TeamMessage{}, false, ErrMailboxFull
	}
	if len(t.mailbox) >= maxMailboxMessages {
		// The oldest delivered message is evicted first. An undelivered message is
		// never dropped, because losing it would silently drop work.
		if !t.evictOldestDeliveredLocked() {
			return TeamMessage{}, false, ErrMailboxFull
		}
	}

	message := &TeamMessage{
		ID:        id,
		From:      sender,
		To:        recipient,
		Topic:     strings.TrimSpace(topic),
		Body:      body,
		CreatedAt: time.Now().UTC(),
	}
	t.mailbox[id] = message
	t.mailOrder = append(t.mailOrder, id)
	return *message, false, nil
}

// pendingForLocked counts the undelivered messages addressed to one recipient.
// Callers hold the lock.
func (t *Team) pendingForLocked(recipient string) int {
	pending := 0
	for _, message := range t.mailbox {
		if message.To == recipient && message.DeliveredAt == nil {
			pending++
		}
	}
	return pending
}

// evictOldestDeliveredLocked drops one already-delivered message. Callers hold the lock.
func (t *Team) evictOldestDeliveredLocked() bool {
	for index, id := range t.mailOrder {
		message, exists := t.mailbox[id]
		if !exists || message.DeliveredAt == nil {
			continue
		}
		delete(t.mailbox, id)
		t.mailOrder = append(t.mailOrder[:index], t.mailOrder[index+1:]...)
		return true
	}
	return false
}

// Receive returns the undelivered messages for a recipient and marks them delivered.
//
// Marking on read rather than on acknowledgement is deliberate: it makes the
// operation idempotent from the caller's side, so a worker that crashes after
// reading does not receive the same instruction twice.
func (t *Team) Receive(recipient string) []TeamMessage {
	t.mu.Lock()
	defer t.mu.Unlock()

	who := strings.TrimSpace(recipient)
	if who == "" {
		who = t.leadName
	}
	now := time.Now().UTC()
	pending := make([]TeamMessage, 0, 4)
	for _, id := range t.mailOrder {
		message, exists := t.mailbox[id]
		if !exists || message.To != who || message.DeliveredAt != nil {
			continue
		}
		message.DeliveredAt = &now
		pending = append(pending, *message)
	}
	return pending
}

// Peek returns the undelivered messages without marking them delivered.
func (t *Team) Peek(recipient string) []TeamMessage {
	t.mu.Lock()
	defer t.mu.Unlock()
	who := strings.TrimSpace(recipient)
	if who == "" {
		who = t.leadName
	}
	pending := make([]TeamMessage, 0, 4)
	for _, id := range t.mailOrder {
		message, exists := t.mailbox[id]
		if !exists || message.To != who || message.DeliveredAt != nil {
			continue
		}
		pending = append(pending, *message)
	}
	return pending
}
