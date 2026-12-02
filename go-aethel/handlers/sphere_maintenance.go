// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_maintenance.go
// Purpose: Start the bounded periodic maintenance schedule once at application startup.
//
// Two stores grow without a request: attachment blobs (a tombstoned metadata record keeps its
// blob until the GC runs) and agent tool-output spills (one file per oversized tool result).
// Both prune operations existed, but only as one-shot actions: the blob GC ran when an
// operator pressed a button, and the spill cap only at startup. This module wires them to the
// scheduler in sphere/attachments, so the reclaim happens on a bounded schedule.
//
// One scheduler, one goroutine, one ticker, one join point. A failing task is logged and does
// not stop the schedule. StartSphereMaintenance is idempotent, so a second call cannot start a
// second goroutine.
package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"go-aethel/agent"
	"go-aethel/sphere/attachments"
)

const (
	// attachmentBlobPruneInterval is the reclaim cadence for orphaned attachment blobs. Hourly
	// would be noise; the blob store only grows on uploads and shrinks by tombstones.
	attachmentBlobPruneInterval = 6 * time.Hour
	// toolOutputSpillPruneInterval matches the spill retention window: the prune is cheap
	// (directory scan), and running it more often than the retention age changes nothing.
	toolOutputSpillPruneInterval = 6 * time.Hour
)

var (
	sphereMaintenanceMu sync.Mutex
	sphereMaintenance   *attachments.MaintenanceScheduler
)

// StartSphereMaintenance starts the process-wide maintenance schedule exactly once.
//
// The context is the application lifecycle context: cancelling it stops the schedule. A failed
// start is returned so the caller can log it; a second call while the schedule is running is a
// no-op and returns nil, because "start once" must be safe to state twice.
func StartSphereMaintenance(ctx context.Context) error {
	return startSphereMaintenance(ctx, attachmentBlobPruneInterval, toolOutputSpillPruneInterval)
}

// startSphereMaintenance is the testable seam: the production intervals are hours, and a test
// must be able to prove the immediate first pass without waiting for one.
func startSphereMaintenance(ctx context.Context, attachmentEvery, spillEvery time.Duration) error {
	if ctx == nil {
		return errors.New("handlers: maintenance requires a context")
	}
	sphereMaintenanceMu.Lock()
	if sphereMaintenance != nil {
		sphereMaintenanceMu.Unlock()
		return nil
	}
	scheduler, err := attachments.NewMaintenanceScheduler(sphereMaintenanceTasks(attachmentEvery, spillEvery), log.Printf)
	if err != nil {
		sphereMaintenanceMu.Unlock()
		return fmt.Errorf("sphere maintenance: %w", err)
	}
	sphereMaintenance = scheduler
	sphereMaintenanceMu.Unlock()

	if err := scheduler.Start(ctx); err != nil {
		sphereMaintenanceMu.Lock()
		if sphereMaintenance == scheduler {
			sphereMaintenance = nil
		}
		sphereMaintenanceMu.Unlock()
		scheduler.Stop()
		return fmt.Errorf("sphere maintenance: %w", err)
	}
	log.Printf("[MAINTENANCE] Zeitplan aktiv: Anhang-Blobs alle %s, Tool-Spills alle %s", attachmentEvery, spillEvery)
	return nil
}

// StopSphereMaintenance cancels the schedule and waits for its goroutine. It is safe to call
// when nothing runs and more than once; tests and a future shutdown hook use it.
func StopSphereMaintenance() {
	sphereMaintenanceMu.Lock()
	scheduler := sphereMaintenance
	sphereMaintenance = nil
	sphereMaintenanceMu.Unlock()
	if scheduler != nil {
		scheduler.Stop()
	}
}

// sphereMaintenanceTasks is the registered work. The two tasks are independent: a failure of
// one is reported by the scheduler and the other still runs.
func sphereMaintenanceTasks(attachmentEvery, spillEvery time.Duration) []attachments.MaintenanceTask {
	return []attachments.MaintenanceTask{
		{Name: "sphere.attachments.blob_prune", Every: attachmentEvery, Run: runAttachmentBlobMaintenance},
		{Name: "agent.tool_output_spill_prune", Every: spillEvery, Run: runToolOutputSpillMaintenance},
	}
}

// runAttachmentBlobMaintenance reclaims unreferenced blobs and, before that, makes sure the
// engine enforces the persisted quota — a lazily initialised workspace could otherwise run
// with the default until the next restart.
func runAttachmentBlobMaintenance(ctx context.Context) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if _, err := getSphereService(); err != nil {
		return 0, fmt.Errorf("sphere workspace unavailable: %w", err)
	}
	quotaErr := applyPersistedSphereAttachmentQuota()
	engine := globalAttachmentsEng
	if engine == nil {
		return 0, errors.Join(quotaErr, errors.New("attachments engine is not initialised"))
	}
	removed, pruneErr := engine.PruneOrphanBlobs()
	return removed, errors.Join(quotaErr, pruneErr)
}

// runToolOutputSpillMaintenance applies the existing age/count retention to the agent's
// oversized tool results. A missing spill directory is an empty store, not a failure.
func runToolOutputSpillMaintenance(ctx context.Context) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return agent.PruneToolOutputSpills(agent.ToolOutputSpillRoot(), agent.ToolOutputSpillMaxAge, agent.ToolOutputSpillMaxFiles)
}
