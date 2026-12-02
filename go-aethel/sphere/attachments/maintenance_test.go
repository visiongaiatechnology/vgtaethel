package attachments

// Scheduler contract for the periodic maintenance loop. The tests use explicit timestamps for
// interval logic and small (10–20 ms) real intervals only for the goroutine lifecycle, so a
// run never waits on an hour-scale ticker.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewMaintenanceSchedulerValidatesTasks(t *testing.T) {
	run := func(context.Context) (int, error) { return 0, nil }
	cases := []struct {
		name  string
		tasks []MaintenanceTask
	}{
		{"no tasks", nil},
		{"empty name", []MaintenanceTask{{Name: "   ", Every: time.Hour, Run: run}}},
		{"duplicate name", []MaintenanceTask{
			{Name: "same", Every: time.Hour, Run: run},
			{Name: "same", Every: 2 * time.Hour, Run: run},
		}},
		{"zero interval", []MaintenanceTask{{Name: "task", Every: 0, Run: run}}},
		{"negative interval", []MaintenanceTask{{Name: "task", Every: -time.Second, Run: run}}},
		{"missing run", []MaintenanceTask{{Name: "task", Every: time.Hour}}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			scheduler, err := NewMaintenanceScheduler(testCase.tasks, nil)
			if err == nil {
				t.Fatalf("NewMaintenanceScheduler accepted invalid tasks: %+v", testCase.tasks)
			}
			if scheduler != nil {
				t.Fatal("a refused task list returned a scheduler")
			}
		})
	}

	valid, err := NewMaintenanceScheduler([]MaintenanceTask{{Name: " task ", Every: time.Hour, Run: run}}, nil)
	if err != nil {
		t.Fatalf("NewMaintenanceScheduler refused a valid task: %v", err)
	}
	if valid == nil {
		t.Fatal("NewMaintenanceScheduler returned nil for a valid task")
	}
}

func TestMaintenanceRunDueRespectsIntervals(t *testing.T) {
	var fastRuns, slowRuns, failingRuns atomic.Int64
	scheduler, err := NewMaintenanceScheduler([]MaintenanceTask{
		{Name: "fast", Every: time.Minute, Run: func(context.Context) (int, error) {
			fastRuns.Add(1)
			return 1, nil
		}},
		{Name: "slow", Every: time.Hour, Run: func(context.Context) (int, error) {
			slowRuns.Add(1)
			return 0, nil
		}},
		{Name: "failing", Every: time.Minute, Run: func(context.Context) (int, error) {
			failingRuns.Add(1)
			return 0, errors.New("kaputt")
		}},
	}, nil)
	if err != nil {
		t.Fatalf("NewMaintenanceScheduler: %v", err)
	}
	t0 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	// First pass: no task has a recorded start, so every task is due.
	first := scheduler.RunDue(context.Background(), t0)
	if len(first) != 3 {
		t.Fatalf("first pass ran %d tasks, want 3", len(first))
	}
	if fastRuns.Load() != 1 || slowRuns.Load() != 1 || failingRuns.Load() != 1 {
		t.Fatalf("first pass counters: fast=%d slow=%d failing=%d", fastRuns.Load(), slowRuns.Load(), failingRuns.Load())
	}
	var failingErr error
	for _, outcome := range first {
		if outcome.Task == "failing" {
			failingErr = outcome.Err
		}
	}
	if failingErr == nil || !strings.Contains(failingErr.Error(), "kaputt") {
		t.Fatalf("a failing task's error was not reported: %v", failingErr)
	}

	// Half the fast interval later: nothing is due.
	if outcomes := scheduler.RunDue(context.Background(), t0.Add(30*time.Second)); len(outcomes) != 0 {
		t.Fatalf("30s after the first pass %d tasks ran, want 0", len(outcomes))
	}

	// One minute later the fast and the failing task are due again, the slow one is not.
	second := scheduler.RunDue(context.Background(), t0.Add(time.Minute))
	if len(second) != 2 {
		t.Fatalf("one minute later %d tasks ran, want 2", len(second))
	}
	if fastRuns.Load() != 2 || failingRuns.Load() != 2 || slowRuns.Load() != 1 {
		t.Fatalf("counters after one minute: fast=%d slow=%d failing=%d", fastRuns.Load(), slowRuns.Load(), failingRuns.Load())
	}

	// A full hour later all three run.
	if outcomes := scheduler.RunDue(context.Background(), t0.Add(time.Hour)); len(outcomes) != 3 {
		t.Fatalf("one hour later %d tasks ran, want 3", len(outcomes))
	}
}

func TestMaintenanceRunDueStopsOnCancelledContext(t *testing.T) {
	var runs atomic.Int64
	scheduler, err := NewMaintenanceScheduler([]MaintenanceTask{
		{Name: "cancelled", Every: time.Minute, Run: func(context.Context) (int, error) {
			runs.Add(1)
			return 0, nil
		}},
	}, nil)
	if err != nil {
		t.Fatalf("NewMaintenanceScheduler: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	outcomes := scheduler.RunDue(ctx, time.Now())
	if runs.Load() != 0 {
		t.Fatalf("a cancelled pass still ran %d tasks", runs.Load())
	}
	if len(outcomes) != 1 || !errors.Is(outcomes[0].Err, context.Canceled) {
		t.Fatalf("cancellation was not reported: %+v", outcomes)
	}
}

func TestMaintenanceSchedulerContainsPanickingTask(t *testing.T) {
	var runs atomic.Int64
	scheduler, err := NewMaintenanceScheduler([]MaintenanceTask{
		{Name: "panic-task", Every: time.Minute, Run: func(context.Context) (int, error) {
			runs.Add(1)
			panic("boom")
		}},
	}, nil)
	if err != nil {
		t.Fatalf("NewMaintenanceScheduler: %v", err)
	}
	t0 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	first := scheduler.RunDue(context.Background(), t0)
	if len(first) != 1 || first[0].Err == nil {
		t.Fatalf("a panicking task did not produce an error outcome: %+v", first)
	}
	if !strings.Contains(first[0].Err.Error(), "panic-task") {
		t.Fatalf("panic outcome does not name the task: %v", first[0].Err)
	}
	// The schedule survives: the task is executed again at its next interval.
	if outcomes := scheduler.RunDue(context.Background(), t0.Add(time.Minute)); len(outcomes) != 1 {
		t.Fatalf("the scheduler stopped after a task panic: %+v", outcomes)
	}
	if runs.Load() != 2 {
		t.Fatalf("panicking task ran %d times, want 2", runs.Load())
	}
}

func TestMaintenanceSchedulerLogsFailuresAndReclaims(t *testing.T) {
	var mutex sync.Mutex
	lines := make([]string, 0, 4)
	logf := func(format string, args ...interface{}) {
		mutex.Lock()
		defer mutex.Unlock()
		lines = append(lines, fmt.Sprintf(format, args...))
	}
	scheduler, err := NewMaintenanceScheduler([]MaintenanceTask{
		{Name: "reclaim", Every: time.Minute, Run: func(context.Context) (int, error) { return 3, nil }},
		{Name: "broken", Every: time.Minute, Run: func(context.Context) (int, error) {
			return 0, errors.New("nicht erreichbar")
		}},
	}, logf)
	if err != nil {
		t.Fatalf("NewMaintenanceScheduler: %v", err)
	}
	scheduler.RunDue(context.Background(), time.Now())
	mutex.Lock()
	defer mutex.Unlock()
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "reclaim") || !strings.Contains(joined, "3") {
		t.Fatalf("a reclaim outcome was not logged: %q", joined)
	}
	if !strings.Contains(joined, "broken") || !strings.Contains(joined, "nicht erreichbar") {
		t.Fatalf("a task failure was not logged: %q", joined)
	}
}

func TestMaintenanceSchedulerStartStop(t *testing.T) {
	var runs atomic.Int64
	scheduler, err := NewMaintenanceScheduler([]MaintenanceTask{
		{Name: "ticker-task", Every: 10 * time.Millisecond, Run: func(context.Context) (int, error) {
			runs.Add(1)
			return 0, nil
		}},
	}, nil)
	if err != nil {
		t.Fatalf("NewMaintenanceScheduler: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := scheduler.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// The first pass is synchronous, so it has already happened when Start returns.
	if got := runs.Load(); got != 1 {
		t.Fatalf("first pass ran %d times, want exactly 1", got)
	}
	// A second start must be refused, not start a second goroutine.
	if err := scheduler.Start(ctx); err == nil {
		t.Fatal("a second Start was accepted")
	}

	deadline := time.Now().Add(2 * time.Second)
	for runs.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("ticker ran only %d times before the deadline", runs.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}

	scheduler.Stop()
	afterStop := runs.Load()
	time.Sleep(30 * time.Millisecond)
	if got := runs.Load(); got != afterStop {
		t.Fatalf("task kept running after Stop: %d -> %d", afterStop, got)
	}
	// Stop is idempotent, and a stopped scheduler cannot be restarted.
	scheduler.Stop()
	if err := scheduler.Start(ctx); err == nil {
		t.Fatal("a stopped scheduler was restarted")
	}
}

func TestMaintenanceSchedulerStopsOnParentContextCancel(t *testing.T) {
	var runs atomic.Int64
	scheduler, err := NewMaintenanceScheduler([]MaintenanceTask{
		{Name: "ctx-task", Every: 10 * time.Millisecond, Run: func(ctx context.Context) (int, error) {
			runs.Add(1)
			return 0, ctx.Err()
		}},
	}, nil)
	if err != nil {
		t.Fatalf("NewMaintenanceScheduler: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := scheduler.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	cancel()
	// Stop waits for the loop, so returning without blocking proves the goroutine left.
	done := make(chan struct{})
	go func() {
		scheduler.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not return after the parent context was cancelled")
	}
	if runs.Load() < 1 {
		t.Fatal("the first pass did not run")
	}
}

func TestMaintenanceSchedulerStopBeforeStart(t *testing.T) {
	scheduler, err := NewMaintenanceScheduler([]MaintenanceTask{
		{Name: "never", Every: time.Hour, Run: func(context.Context) (int, error) { return 0, nil }},
	}, nil)
	if err != nil {
		t.Fatalf("NewMaintenanceScheduler: %v", err)
	}
	scheduler.Stop()
	scheduler.Stop()
	if err := scheduler.Start(context.Background()); err == nil {
		t.Fatal("Start after Stop was accepted")
	}
}
