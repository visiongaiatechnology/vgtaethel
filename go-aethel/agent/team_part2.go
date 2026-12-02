package agent

import (
	"context"
	"errors"
	"fmt"
	"go-aethel/security"
	"log"
	"sort"
	"strings"
	"time"
)

// Ack records that a delivered message was acted on.
func (t *Team) Ack(messageIDValue, recipient string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	message, exists := t.mailbox[strings.TrimSpace(messageIDValue)]
	if !exists {
		return errors.New("team: no such message")
	}
	who := strings.TrimSpace(recipient)
	if who != "" && message.To != who {
		return errors.New("team: the message is addressed to another recipient")
	}
	if message.DeliveredAt == nil {
		return errors.New("team: the message has not been delivered yet")
	}
	if message.AckedAt == nil {
		now := time.Now().UTC()
		message.AckedAt = &now
	}
	return nil
}

// ── board ──────────────────────────────────────────────────────────────────

// AddTask creates a board entry.
func (t *Team) AddTask(title string, dependsOn []string) (BoardTask, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.disposed {
		return BoardTask{}, ErrTeammateDisposed
	}
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		return BoardTask{}, errors.New("team: a task needs a title")
	}
	if len([]rune(cleanTitle)) > 300 {
		cleanTitle = string([]rune(cleanTitle)[:300])
	}
	if len(t.tasks) >= maxBoardTasks {
		return BoardTask{}, ErrTaskLimit
	}
	if len(dependsOn) > maxTaskDependencies {
		return BoardTask{}, errors.New("team: too many dependencies")
	}

	// De-duplicate and validate dependencies. A dependency on a task that does not
	// exist would block forever, so it is refused at creation rather than at claim.
	seen := make(map[string]bool, len(dependsOn))
	clean := make([]string, 0, len(dependsOn))
	for _, dependency := range dependsOn {
		id := strings.TrimSpace(dependency)
		if id == "" || seen[id] {
			continue
		}
		if _, exists := t.tasks[id]; !exists {
			return BoardTask{}, fmt.Errorf("team: dependency %q does not exist", id)
		}
		seen[id] = true
		clean = append(clean, id)
	}

	now := time.Now().UTC()
	task := &BoardTask{
		ID:        fmt.Sprintf("task_%d", len(t.tasks)+1),
		Title:     cleanTitle,
		Status:    BoardOpen,
		Revision:  1,
		DependsOn: clean,
		CreatedAt: now,
		UpdatedAt: now,
	}
	t.tasks[task.ID] = task
	t.taskOrder = append(t.taskOrder, task.ID)
	return *task, nil
}

// successorsOfLocked returns the tasks that depend on the given task. Callers hold the lock.
func (t *Team) successorsOfLocked(taskID string) []string {
	var successors []string
	for _, id := range t.taskOrder {
		task, exists := t.tasks[id]
		if !exists {
			continue
		}
		for _, dependency := range task.DependsOn {
			if dependency == taskID {
				successors = append(successors, id)
				break
			}
		}
	}
	return successors
}

// dependenciesDoneLocked reports whether every dependency of a task is complete.
func (t *Team) dependenciesDoneLocked(task *BoardTask) bool {
	for _, dependency := range task.DependsOn {
		other, exists := t.tasks[dependency]
		if !exists || other.Status != BoardDone {
			return false
		}
	}
	return true
}

// Claim assigns a task to a teammate.
//
// Claiming is the operation two workers race on, so it is the one that checks
// ownership: an already-claimed task is refused rather than reassigned, because a
// silent reassignment would have two workers doing the same work and one of them
// discarding its result.
func (t *Team) Claim(taskID, owner string) (BoardTask, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	task, exists := t.tasks[strings.TrimSpace(taskID)]
	if !exists {
		return BoardTask{}, ErrTaskUnknown
	}
	who := strings.TrimSpace(owner)
	if who != t.leadName {
		if _, exists := t.teammates[who]; !exists {
			return BoardTask{}, ErrTeammateUnknown
		}
	}
	if terminalBoardStatuses[task.Status] {
		return BoardTask{}, fmt.Errorf("team: task %s is already %s", task.ID, task.Status)
	}
	if task.Owner != "" && task.Owner != who {
		return BoardTask{}, ErrTaskClaimed
	}
	if !t.dependenciesDoneLocked(task) {
		// Blocked rather than refused: the task is real, it just cannot start yet, and
		// the board records that so a status view explains itself.
		task.Status = BoardBlocked
		task.UpdatedAt = time.Now().UTC()
		task.Revision++
		return *task, ErrTaskBlocked
	}

	task.Owner = who
	task.Status = BoardClaimed
	task.UpdatedAt = time.Now().UTC()
	task.Revision++
	return *task, nil
}

// UpdateTask writes a task under optimistic concurrency control.
//
// expectedRevision is what the caller read. A mismatch means another writer moved
// first, and the write is refused so the caller can re-read instead of overwriting.
func (t *Team) UpdateTask(requester, taskID string, expectedRevision int, status BoardTaskStatus, result string) (BoardTask, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	task, exists := t.tasks[strings.TrimSpace(taskID)]
	if !exists {
		return BoardTask{}, ErrTaskUnknown
	}
	// Owner-or-lead authorization. Without it any worker could complete or reopen a
	// task another worker owns, which is how a board stops describing who did what.
	// An unowned task is mutable by the lead only.
	who := strings.TrimSpace(requester)
	if who == "" {
		who = t.leadName
	}
	if who != t.leadName && (task.Owner == "" || task.Owner != who) {
		return BoardTask{}, ErrTaskUnauthorized
	}
	if task.Revision != expectedRevision {
		return BoardTask{}, fmt.Errorf("%w (task %s is at revision %d, caller had %d)",
			ErrRevisionConflict, task.ID, task.Revision, expectedRevision)
	}
	if result != "" {
		if len([]rune(result)) > 2000 {
			result = string([]rune(result)[:2000])
		}
		task.Result = result
	}
	if status != "" {
		task.Status = status
	}
	task.UpdatedAt = time.Now().UTC()
	task.Revision++
	return *task, nil
}

// Reassign hands a task to another teammate. Lead-only, because moving work between
// workers is a coordination decision rather than a claim.
func (t *Team) Reassign(requester, taskID, newOwner string) (BoardTask, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if who := strings.TrimSpace(requester); who != "" && who != t.leadName {
		return BoardTask{}, ErrLeadOnlyAction
	}
	task, exists := t.tasks[strings.TrimSpace(taskID)]
	if !exists {
		return BoardTask{}, ErrTaskUnknown
	}
	owner := strings.TrimSpace(newOwner)
	if owner != t.leadName {
		if _, exists := t.teammates[owner]; !exists {
			return BoardTask{}, ErrTeammateUnknown
		}
	}
	task.Owner = owner
	task.UpdatedAt = time.Now().UTC()
	task.Revision++
	return *task, nil
}

// ── status, wait, interrupt ────────────────────────────────────────────────

// TeamSnapshot is a consistent view of the whole team for a status display.
type TeamSnapshot struct {
	LeadRunID   string         `json:"lead_run_id"`
	Teammates   []Teammate     `json:"teammates"`
	Tasks       []BoardTask    `json:"tasks"`
	PendingMail int            `json:"pending_mail"`
	Disposed    bool           `json:"disposed"`
	Counts      map[string]int `json:"counts"`
}

// Status returns a consistent snapshot.
//
// The slices are copies sorted by name, so two reads of an unchanged team produce
// identical JSON. A status display that reshuffles itself between polls is
// unreadable.
func (t *Team) Status() TeamSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.snapshotLocked()
}

func (t *Team) snapshotLocked() TeamSnapshot {
	snapshot := TeamSnapshot{
		LeadRunID: t.leadRunID,
		Disposed:  t.disposed,
		Counts:    make(map[string]int, len(terminalTeammateStatuses)+4),
	}
	names := append([]string(nil), t.order...)
	sort.Strings(names)
	for _, name := range names {
		teammate, exists := t.teammates[name]
		if !exists {
			continue
		}
		snapshot.Teammates = append(snapshot.Teammates, *teammate)
		snapshot.Counts[string(teammate.Status)]++
	}
	taskIDs := append([]string(nil), t.taskOrder...)
	sort.Strings(taskIDs)
	for _, id := range taskIDs {
		if task, exists := t.tasks[id]; exists {
			snapshot.Tasks = append(snapshot.Tasks, *task)
		}
	}
	for _, message := range t.mailbox {
		if message.DeliveredAt == nil {
			snapshot.PendingMail++
		}
	}
	return snapshot
}

// Wait blocks until every named teammate reaches a terminal state, or the context
// ends.
//
// Teammates that are already terminal are not waited for. An empty name list waits
// for all of them.
//
// The context is not decoration: the previous delegation blocked on a bare channel
// select with no cancellation path, so cancelling a parent left its child running
// with nothing left to collect its result. Wait returns on cancellation and the
// caller disposes, which is what closes that gap.
func (t *Team) Wait(ctx context.Context, names ...string) error {
	if ctx == nil {
		return errors.New("team: waiting requires a context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Teammates are driven by the run engine, so this polls the lifecycle state it is
	// told about rather than observing the runs directly. The interval is bounded and
	// short enough to feel immediate without spinning.
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if t.allTerminal(names) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (t *Team) allTerminal(names []string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(names) == 0 {
		if len(t.teammates) == 0 {
			return true
		}
		for _, teammate := range t.teammates {
			if !terminalTeammateStatuses[teammate.Status] {
				return false
			}
		}
		return true
	}
	for _, name := range names {
		teammate, exists := t.teammates[strings.TrimSpace(name)]
		if !exists {
			continue
		}
		if !terminalTeammateStatuses[teammate.Status] {
			return false
		}
	}
	return true
}

// Interrupt asks a teammate to stop at its next step boundary.
//
// Interrupt is deliberately not Cancel. A running child may be in the middle of a
// tool call, and killing it there can leave an effect half-applied. The request is
// recorded and observed cooperatively; Cancel stays available as the hard stop for
// a child that will not yield.
func (t *Team) Interrupt(requester, name, reason string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Lead-only, matching spawn. A worker that could interrupt its peers could stop
	// work it does not own, which is a coordination authority the operator never
	// granted it. An empty requester means the lead, as everywhere else in this file.
	if who := strings.TrimSpace(requester); who != "" && who != t.leadName {
		return ErrLeadOnlyAction
	}
	teammate, exists := t.teammates[strings.TrimSpace(name)]
	if !exists {
		return ErrTeammateUnknown
	}
	if terminalTeammateStatuses[teammate.Status] {
		return fmt.Errorf("%w: %s is %s", ErrInterruptRejected, name, teammate.Status)
	}
	teammate.InterruptRequested = true
	teammate.InterruptReason = strings.TrimSpace(reason)
	teammate.Status = TeammateWaiting
	teammate.UpdatedAt = time.Now().UTC()
	return nil
}

// InterruptRequested reports whether a teammate has a pending interrupt, so a
// worker can check at its step boundary.
func (t *Team) InterruptRequested(name string) (bool, string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	teammate, exists := t.teammates[strings.TrimSpace(name)]
	if !exists {
		return false, ""
	}
	return teammate.InterruptRequested, teammate.InterruptReason
}

// ── lifecycle and disposal ─────────────────────────────────────────────────

// Dispose tears down one teammate.
//
// It cancels the underlying run when the teammate is still working, so disposal
// means the work has actually stopped and not merely been forgotten. The teammate is
// kept in the record with a terminal status, because a status view that loses an
// entry cannot explain what happened to it.
func (t *Team) Dispose(name string) error {
	t.mu.Lock()
	teammate, exists := t.teammates[strings.TrimSpace(name)]
	if !exists {
		t.mu.Unlock()
		return ErrTeammateUnknown
	}
	if terminalTeammateStatuses[teammate.Status] && teammate.Status != TeammateCompleted {
		t.mu.Unlock()
		return nil
	}
	runID := teammate.RunID
	wasWorking := !terminalTeammateStatuses[teammate.Status]
	teammate.Status = TeammateDisposed
	teammate.UpdatedAt = time.Now().UTC()
	cancel := t.cancelChildren
	t.mu.Unlock()

	if wasWorking && cancel != nil && runID != "" {
		// A run that already finished needs no cancellation, but a failure here is
		// reported rather than discarded: the teammate is already marked disposed, so
		// this log line is the only remaining trace that its run may still be alive.
		if err := cancel(runID); err != nil {
			log.Printf("[TEAM] Lauf %s von %q konnte nicht abgebrochen werden: %v", runID, teammate.Name, err)
		}
	}
	return nil
}

// DisposeAll tears the whole team down and marks it unusable.
//
// Releases every task a disposed teammate owned back to open, so a caller that
// disposes a worker mid-flight does not leave tasks claimed by nobody.
func (t *Team) DisposeAll() {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.disposed = true
	cancel := t.cancelChildren
	var runIDs []string
	for _, name := range t.order {
		teammate, exists := t.teammates[name]
		if !exists {
			continue
		}
		if !terminalTeammateStatuses[teammate.Status] {
			runIDs = append(runIDs, teammate.RunID)
		}
		teammate.Status = TeammateDisposed
		teammate.UpdatedAt = time.Now().UTC()
	}
	for _, id := range t.taskOrder {
		task, exists := t.tasks[id]
		if !exists || task.Status == BoardDone {
			continue
		}
		if task.Owner != "" {
			task.Owner = ""
			task.Status = BoardOpen
			task.Revision++
			task.UpdatedAt = time.Now().UTC()
		}
	}

	if cancel != nil && len(runIDs) > 0 {
		// Cancellation happens after the state is consistent, so a status read taken
		// during teardown never shows a disposed team with live workers.
		//
		// It runs through the supervised background-task path rather than a bare
		// goroutine: a panic inside a cancellation would otherwise take the process
		// down at the exact moment it is tearing work down.
		security.ProtectBackgroundTask("agent.team_dispose", func() {
			for _, runID := range runIDs {
				// A failed cancellation is reported rather than discarded. The team is
				// being disposed because the run is over; a worker that could not be
				// cancelled outlives its supervisor, and that is exactly the orphan
				// condition this package exists to prevent.
				if err := cancel(runID); err != nil {
					log.Printf("[TEAM] Lauf %s konnte beim Aufräumen nicht abgebrochen werden: %v", runID, err)
				}
			}
		})
	}
}

// Disposed reports whether the team has been torn down.
func (t *Team) Disposed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.disposed
}

// ── persistence ────────────────────────────────────────────────────────────

// teamState is the on-disk form. It carries a version so a future change can migrate
// rather than misinterpret.
type teamState struct {
	Version   int           `json:"version"`
	LeadRunID string        `json:"lead_run_id"`
	SavedAt   time.Time     `json:"saved_at"`
	Teammates []Teammate    `json:"teammates"`
	Messages  []TeamMessage `json:"messages"`
	Tasks     []BoardTask   `json:"tasks"`
	Disposed  bool          `json:"disposed"`
}
