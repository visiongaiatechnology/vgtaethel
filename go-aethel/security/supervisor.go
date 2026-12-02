// STATUS: DIAMANT VGT SUPREME
package security

import (
	"fmt"
	"log"
	"runtime/debug"
	"strings"
)

// ────────────────────────────────────────────────────────────────────
// DETACHED WORKER SUPERVISION
//
// A panic inside a goroutine that net/http does not own terminates the entire
// process. Aethel runs many long-lived workers outside any request: the
// intelligence proactive loop, the Global Watch monitor, GEOINT collectors, the
// agent run driver, the scheduled task engine, provider discovery, mail sync.
// A single defect in any of them took the whole application down, which the
// operator experiences as Aethel crashing.
//
// ProtectBackgroundTask is the explicit recovery boundary for exactly those
// workers. It is the only place in the runtime where a panic is swallowed, and
// it always reports what happened.
// ────────────────────────────────────────────────────────────────────

// maximumBackgroundFaultDetail bounds the panic text that reaches the UI log.
const maximumBackgroundFaultDetail = 300

// ProtectBackgroundTask runs one detached background invocation and contains a
// panic.
//
// Callers keep their own ticker or lifecycle: run should be a single loop
// iteration, a single job or a complete one-shot task. A contained fault
// therefore never stops the schedule and never stops the application.
func ProtectBackgroundTask(kind string, run func()) {
	_ = CaptureBackgroundFault(kind, run)
}

// CaptureBackgroundFault contains a panic in a detached worker and returns a
// non-nil error describing it.
//
// This is the variant for workers that must publish a result — into a channel,
// a map or a cache — even when they fail. Containing a panic without completing
// the fan-in would turn a crash into a deadlock, which is strictly worse.
func CaptureBackgroundFault(kind string, run func()) (fault error) {
	if run == nil {
		return nil
	}
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}
		detail := boundedFaultDetail(fmt.Sprint(recovered))
		LogKernelActivity("BACKGROUND_FAULT", boundedFaultKind(kind), detail)
		log.Printf("[BACKGROUND-FAULT] %s: %v\n%s", kind, recovered, boundedFaultStack())
		fault = fmt.Errorf("background worker %s failed: %s", boundedFaultKind(kind), detail)
	}()
	run()
	return nil
}

// ProtectBackgroundWorker is the lifecycle variant for a worker that owns its
// own loop. The loop itself must call ProtectBackgroundTask per iteration when
// it must survive a fault; this wrapper contains a fault in the loop scaffolding.
func ProtectBackgroundWorker(kind string, worker func()) {
	ProtectBackgroundTask(kind, worker)
}

func boundedFaultKind(kind string) string {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return "unnamed-worker"
	}
	if len(kind) > 80 {
		return kind[:80]
	}
	return kind
}

func boundedFaultDetail(detail string) string {
	detail = strings.Join(strings.Fields(detail), " ")
	if len(detail) > maximumBackgroundFaultDetail {
		return detail[:maximumBackgroundFaultDetail] + "…"
	}
	return detail
}

// boundedFaultStack returns a shortened stack so a fault is diagnosable from
// the local log without dumping an unbounded trace.
func boundedFaultStack() string {
	stack := debug.Stack()
	const maximum = 4000
	if len(stack) > maximum {
		stack = stack[:maximum]
	}
	return string(stack)
}
