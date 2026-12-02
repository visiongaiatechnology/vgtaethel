// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/attachments/maintenance.go
// Purpose: Bounded periodic maintenance schedule for stores that grow without a request.
//
// Both reclaim jobs existed as one-shot operations: attachment blobs were freed only when the
// operator clicked "BLOBS BEREINIGEN", and agent tool-output spills were capped only once at
// startup. Unbounded growth is exactly the failure a schedule prevents. This file owns the
// schedule, not the work: a caller registers tasks, the scheduler runs them on one goroutine
// with one ticker, and every pass is contained by the security supervisor so a panicking task
// cannot take the process down.
//
// Deliberately not a job system: no queue, no retries, no persistence. Each task is a bounded
// function that reports how many entries it reclaimed, and the first pass runs synchronously
// so startup reclamation has happened before Start returns.

package attachments

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"go-aethel/security"
)

// MaintenanceTask is one periodic reclaim job.
type MaintenanceTask struct {
	// Name identifies the task in logs and must be unique within one scheduler.
	Name string
	// Every is the interval between two starts of the task. A failed pass is reported and
	// retried at the next interval, not immediately.
	Every time.Duration
	// Run performs one pass and returns the number of entries it reclaimed. It receives a
	// context that is cancelled when the scheduler stops; a long task must honour it.
	Run func(context.Context) (int, error)
}

// MaintenanceOutcome is the reported result of one task pass.
type MaintenanceOutcome struct {
	Task    string
	Removed int
	Err     error
	RanAt   time.Time
}

// MaintenanceScheduler runs registered tasks on exactly one goroutine.
//
// A zero value is not usable: construct it with NewMaintenanceScheduler.
type MaintenanceScheduler struct {
	tasks []MaintenanceTask
	tick  time.Duration
	logf  func(format string, args ...interface{})

	// runMu serialises passes. The loop is the only caller in production; tests call RunDue
	// directly, and a serialised pass keeps the last-run bookkeeping honest either way.
	runMu sync.Mutex
	// mu guards the lifecycle fields and the last-run map.
	mu      sync.Mutex
	lastRun map[string]time.Time
	started bool
	stopped bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// NewMaintenanceScheduler validates and copies the task list. It never starts work.
//
// logf may be nil: the scheduler then runs without logging. Every task must carry a non-empty
// unique name, a positive interval and a run function; a schedule with no tasks is refused
// rather than started as a goroutine that does nothing.
func NewMaintenanceScheduler(tasks []MaintenanceTask, logf func(format string, args ...interface{})) (*MaintenanceScheduler, error) {
	if len(tasks) == 0 {
		return nil, errors.New("attachments: maintenance scheduler needs at least one task")
	}
	seen := make(map[string]struct{}, len(tasks))
	copied := make([]MaintenanceTask, 0, len(tasks))
	tick := time.Duration(0)
	for _, task := range tasks {
		name := strings.TrimSpace(task.Name)
		if name == "" {
			return nil, errors.New("attachments: maintenance task name is required")
		}
		if _, duplicate := seen[name]; duplicate {
			return nil, fmt.Errorf("attachments: duplicate maintenance task %q", name)
		}
		seen[name] = struct{}{}
		if task.Every <= 0 {
			return nil, fmt.Errorf("attachments: maintenance task %q needs a positive interval", name)
		}
		if task.Run == nil {
			return nil, fmt.Errorf("attachments: maintenance task %q needs a run function", name)
		}
		if tick == 0 || task.Every < tick {
			tick = task.Every
		}
		copied = append(copied, MaintenanceTask{Name: name, Every: task.Every, Run: task.Run})
	}
	return &MaintenanceScheduler{
		tasks:   copied,
		tick:    tick,
		logf:    logf,
		lastRun: make(map[string]time.Time, len(copied)),
	}, nil
}

// Start runs the first pass synchronously and then keeps the schedule on one goroutine.
//
// The synchronous first pass is deliberate: startup reclamation must be finished when Start
// returns, so the operator never sees a stale orphan count and a test never has to sleep for
// it. Only the subsequent passes are asynchronous.
func (s *MaintenanceScheduler) Start(ctx context.Context) error {
	if s == nil {
		return errors.New("attachments: maintenance scheduler is nil")
	}
	if ctx == nil {
		return errors.New("attachments: maintenance context is required")
	}

	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("attachments: maintenance scheduler is already started")
	}
	if s.stopped {
		s.mu.Unlock()
		return errors.New("attachments: maintenance scheduler cannot be restarted after Stop")
	}
	s.started = true
	s.mu.Unlock()

	runCtx, cancel := context.WithCancel(ctx)
	// First pass: all tasks are due because no task has a recorded start yet.
	s.RunDue(runCtx, time.Now())

	s.mu.Lock()
	if s.stopped {
		// Stop raced the first pass. Report it instead of publishing a goroutine that
		// nobody is left to join.
		s.mu.Unlock()
		cancel()
		return errors.New("attachments: maintenance scheduler was stopped while starting")
	}
	s.cancel = cancel
	// Register the goroutine before it exists so a concurrent Stop cannot return from
	// wg.Wait before the goroutine has been joined.
	s.wg.Add(1)
	s.mu.Unlock()

	go security.ProtectBackgroundWorker("sphere.attachments.maintenance", func() {
		defer s.wg.Done()
		ticker := time.NewTicker(s.tick)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case now := <-ticker.C:
				s.RunDue(runCtx, now)
			}
		}
	})
	return nil
}

// Stop cancels the schedule and waits for its goroutine. It is safe to call more than once.
//
// Stop does not interrupt a task that ignores its context; tasks must honour cancellation.
func (s *MaintenanceScheduler) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.stopped = true
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

// RunDue executes every task whose interval has elapsed since its previous start and returns
// one outcome per executed task, in registration order. A failing task is reported but does
// not stop the others; a cancelled context stops the pass before the next task starts.
func (s *MaintenanceScheduler) RunDue(ctx context.Context, now time.Time) []MaintenanceOutcome {
	if s == nil {
		return nil
	}
	// A nil context means "no cancellation" for the exposed pass; the loop itself always
	// receives a cancellable context from Start.
	if ctx == nil {
		ctx = context.Background()
	}
	s.runMu.Lock()
	defer s.runMu.Unlock()

	outcomes := make([]MaintenanceOutcome, 0, len(s.tasks))
	for _, task := range s.tasks {
		s.mu.Lock()
		last := s.lastRun[task.Name]
		s.mu.Unlock()
		if !last.IsZero() && now.Sub(last) < task.Every {
			continue
		}
		if err := ctx.Err(); err != nil {
			outcomes = append(outcomes, MaintenanceOutcome{Task: task.Name, Err: err, RanAt: now})
			return outcomes
		}
		outcomes = append(outcomes, s.runTask(ctx, task, now))
	}
	return outcomes
}

// runTask performs one contained pass. A panic inside the task is converted into an error by
// the supervisor, so the schedule survives it instead of the process dying. Every outcome is
// logged here, so the loop and a direct RunDue report the same way.
func (s *MaintenanceScheduler) runTask(ctx context.Context, task MaintenanceTask, now time.Time) MaintenanceOutcome {
	outcome := MaintenanceOutcome{Task: task.Name, RanAt: now}
	fault := security.CaptureBackgroundFault(task.Name, func() {
		outcome.Removed, outcome.Err = task.Run(ctx)
	})
	if fault != nil {
		outcome.Err = fault
	}
	// A failed pass still counts as that interval's attempt: retrying a repeatedly failing
	// task on every tick of the shortest interval would turn one broken job into a log
	// storm, and the next scheduled interval is soon enough.
	s.mu.Lock()
	s.lastRun[task.Name] = now
	s.mu.Unlock()
	s.logOutcome(outcome)
	return outcome
}

func (s *MaintenanceScheduler) logOutcome(outcome MaintenanceOutcome) {
	if s.logf == nil {
		return
	}
	switch {
	case outcome.Err == nil && outcome.Removed > 0:
		s.logf("[MAINTENANCE] %s: %d bereinigt", outcome.Task, outcome.Removed)
	case outcome.Err != nil && !errors.Is(outcome.Err, context.Canceled):
		s.logf("[MAINTENANCE] %s fehlgeschlagen: %v", outcome.Task, outcome.Err)
	}
}
