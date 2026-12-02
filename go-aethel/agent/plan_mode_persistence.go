package agent

// STATUS: DIAMANT VGT SUPREME
//
// PLAN-MODE PERSISTENCE (READ + ATOMIC WRITE)
//
// Reading validates the whole document; writing uses a temporary file in the
// target directory, fsync, rename and 0600. Neither function takes a store
// lock, so the store can hold its state lock only around memory operations.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// loadPlanDocument reads and validates one document without touching the store
// lock. The returned slice is sorted oldest-first.
func loadPlanDocument(path string) ([]Plan, error) {
	if strings.TrimSpace(path) == "" {
		return nil, ErrPlanStoreUnavailable
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %v", ErrPlanStoreCorrupt, err)
	}
	// An empty file is not a fresh store: the atomic writer never produces one.
	// Treating it as empty would silently discard a damaged decision record.
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("%w: document is empty", ErrPlanStoreCorrupt)
	}
	var document planStoreDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPlanStoreCorrupt, err)
	}
	// A version-1 document predates the plan→run link. Its records are a strict
	// subset of the current schema, so it is accepted and rewritten as the current
	// version on the next mutation. Any other version is refused: an unknown format
	// must never be guessed at.
	if document.SchemaVersion != PlanStoreSchemaVersion && document.SchemaVersion != planStoreLegacySchemaVersion {
		return nil, fmt.Errorf("%w: schema version %d, want %d (or legacy %d)",
			ErrPlanStoreCorrupt, document.SchemaVersion, PlanStoreSchemaVersion, planStoreLegacySchemaVersion)
	}
	seen := make(map[string]bool, len(document.Plans))
	for _, plan := range document.Plans {
		if err := validatePersistedPlan(plan); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrPlanStoreCorrupt, err)
		}
		if seen[plan.ID] {
			return nil, fmt.Errorf("%w: duplicate plan id %q", ErrPlanStoreCorrupt, plan.ID)
		}
		seen[plan.ID] = true
	}
	plans := append([]Plan(nil), document.Plans...)
	sortPlansNewestLast(plans)
	return plans, nil
}

func encodePlanDocument(plans []Plan) ([]byte, error) {
	ordered := append([]Plan(nil), plans...)
	sortPlansNewestLast(ordered)
	document := planStoreDocument{SchemaVersion: PlanStoreSchemaVersion, Plans: ordered}
	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("plan store encode: %w", err)
	}
	return data, nil
}

// writePlanDocument writes the document atomically. The temporary file is created
// in the target directory (same volume, so rename is atomic), fsynced, and
// renamed over the destination. The temporary file is removed on every failure
// path. It performs no locking; callers hold persistMu.
func writePlanDocument(path string, data []byte) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, planStoreDirMode); err != nil {
		return fmt.Errorf("plan store directory: %w", err)
	}
	temporary, err := os.CreateTemp(directory, ".agent-plans-*.tmp")
	if err != nil {
		return fmt.Errorf("plan store temporary file: %w", err)
	}
	temporaryPath := temporary.Name()
	committed := false
	defer func() {
		_ = temporary.Close()
		if !committed {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err := temporary.Chmod(planStoreFileMode); err != nil {
		return fmt.Errorf("plan store permissions: %w", err)
	}
	if _, err := temporary.Write(data); err != nil {
		return fmt.Errorf("plan store write: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("plan store fsync: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("plan store close: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("plan store commit: %w", err)
	}
	committed = true
	return nil
}
