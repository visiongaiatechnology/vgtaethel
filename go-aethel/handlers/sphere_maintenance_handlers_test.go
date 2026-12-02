package handlers

// Wiring contract for the periodic maintenance schedule. The scheduler itself (interval logic,
// ticker lifecycle, panic containment) is tested in sphere/attachments/maintenance_test.go;
// here the app-level start-once contract and both registered reclaim jobs are pinned.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go-aethel/agent"
	"go-aethel/security"
)

func TestSphereMaintenanceTasksCoverBothStores(t *testing.T) {
	tasks := sphereMaintenanceTasks(time.Hour, 90*time.Minute)
	if len(tasks) != 2 {
		t.Fatalf("maintenance registers %d tasks, want 2", len(tasks))
	}
	names := map[string]time.Duration{}
	for _, task := range tasks {
		if strings.TrimSpace(task.Name) == "" {
			t.Fatal("a maintenance task has no name")
		}
		if task.Run == nil {
			t.Fatalf("maintenance task %q has no run function", task.Name)
		}
		names[task.Name] = task.Every
	}
	if names["sphere.attachments.blob_prune"] != time.Hour {
		t.Fatalf("attachment prune interval = %v: %+v", names["sphere.attachments.blob_prune"], names)
	}
	if names["agent.tool_output_spill_prune"] != 90*time.Minute {
		t.Fatalf("spill prune interval = %v: %+v", names["agent.tool_output_spill_prune"], names)
	}
}

func TestStartSphereMaintenanceRequiresContext(t *testing.T) {
	if err := startSphereMaintenance(nil, time.Hour, time.Hour); err == nil {
		t.Fatal("startSphereMaintenance(nil) returned no error")
	}
}

func TestSphereMaintenanceStartsOnceAndPrunesOrphans(t *testing.T) {
	withinTempWorkspace(t)
	initTestSphereEnv(t)
	ownerID := createAttachmentOwner(t)

	upload := uploadAttachment(t, ownerID, "temporaer.bin", "text/plain", []byte("temporär"))
	if upload.Code != http.StatusOK {
		t.Fatalf("upload returned %d: %s", upload.Code, upload.Body.String())
	}
	var created struct {
		Attachment struct {
			ID string `json:"id"`
		} `json:"attachment"`
	}
	if err := json.Unmarshal(upload.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode upload: %v", err)
	}
	deleteRecorder := httptest.NewRecorder()
	HandleSphereAttachments(deleteRecorder, httptest.NewRequest(http.MethodDelete, "/v1/sphere/attachments?id="+created.Attachment.ID, nil))
	if deleteRecorder.Code != http.StatusOK {
		t.Fatalf("delete returned %d: %s", deleteRecorder.Code, deleteRecorder.Body.String())
	}
	before, err := globalAttachmentsEng.Stats()
	if err != nil {
		t.Fatalf("Stats before prune: %v", err)
	}
	if before.OrphanFiles < 1 {
		t.Fatalf("test setup produced no orphan blob: %+v", before)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		StopSphereMaintenance()
	})
	if err := startSphereMaintenance(ctx, time.Hour, time.Hour); err != nil {
		t.Fatalf("startSphereMaintenance: %v", err)
	}
	// The first pass is synchronous, so the orphan must be gone when Start returns.
	after, err := globalAttachmentsEng.Stats()
	if err != nil {
		t.Fatalf("Stats after prune: %v", err)
	}
	if after.OrphanFiles != 0 {
		t.Fatalf("the startup pass left %d orphan blobs", after.OrphanFiles)
	}

	// "Start once" is safe to state twice: the second call must not start a second scheduler.
	first := sphereMaintenance
	if first == nil {
		t.Fatal("maintenance scheduler was not registered")
	}
	if err := startSphereMaintenance(ctx, time.Hour, time.Hour); err != nil {
		t.Fatalf("second start returned an error: %v", err)
	}
	if sphereMaintenance != first {
		t.Fatal("a second start replaced the running scheduler")
	}

	// Stop is idempotent, and a stopped schedule can be started again because the global is
	// cleared (the production caller starts once; tests need the lifecycle).
	StopSphereMaintenance()
	if sphereMaintenance != nil {
		t.Fatal("StopSphereMaintenance left a scheduler registered")
	}
	StopSphereMaintenance()
	if err := startSphereMaintenance(ctx, time.Hour, time.Hour); err != nil {
		t.Fatalf("restart after Stop: %v", err)
	}
}

func TestSphereMaintenancePrunesOldToolOutputSpills(t *testing.T) {
	root := withinTempWorkspace(t)
	initTestSphereEnv(t)

	spillDirectory := filepath.Join(root, security.WorkspaceDir, "agent_outputs", "run-1")
	if err := os.MkdirAll(spillDirectory, 0700); err != nil {
		t.Fatalf("create spill directory: %v", err)
	}
	expired := filepath.Join(spillDirectory, "riesiger-output.txt")
	if err := os.WriteFile(expired, []byte("alt"), 0600); err != nil {
		t.Fatalf("write spill file: %v", err)
	}
	oldTime := time.Now().Add(-(agent.ToolOutputSpillMaxAge + time.Hour))
	if err := os.Chtimes(expired, oldTime, oldTime); err != nil {
		t.Fatalf("age spill file: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		StopSphereMaintenance()
	})
	if err := startSphereMaintenance(ctx, time.Hour, time.Hour); err != nil {
		t.Fatalf("startSphereMaintenance: %v", err)
	}
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Fatalf("expired tool-output spill was not pruned (stat err=%v)", err)
	}
}
