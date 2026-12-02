package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// STATUS: DIAMANT VGT SUPREME
//
// TEAM COORDINATION CONTRACT
//
// These tests attack the coordination layer rather than demonstrate it. Each one
// encodes a rule that, if it stopped holding, would produce the failure the rule
// exists to prevent: a duplicated instruction, two workers on one task, a lost
// message, or a worker nobody can account for.

func newTestTeam() *Team {
	return NewTeam("run_lead", nil)
}

// TestOnlyTheLeadMaySpawn covers the property that keeps the delegation tree one
// level deep no matter how many teammates exist.
func TestOnlyTheLeadMaySpawn(t *testing.T) {
	team := newTestTeam()
	if _, err := team.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatalf("the lead could not spawn: %v", err)
	}
	// A worker asking for a worker is refused here, and again by the delegation depth
	// check in the run engine. Two guards because this is the bounded fan-out property.
	_, err := team.Spawn(SpawnRequest{
		Name: "grandchild", ProfileID: "analyst", RunID: "run_2", RequesterName: "worker",
	})
	if err != ErrLeadOnlySpawn {
		t.Fatalf("a worker was allowed to spawn: %v", err)
	}
}

// TestTeammateNamesAreWhitelisted covers a name that reaches logs, a JSON file and a
// UI. Anything ambiguous there is a defect waiting to happen.
func TestTeammateNamesAreWhitelisted(t *testing.T) {
	team := newTestTeam()
	rejected := []string{
		"", "   ", "lead", "Worker", "worker one", "worker/path", "worker.json",
		"../../etc/passwd", "worker\x00null", strings.Repeat("a", 100),
	}
	for index, name := range rejected {
		if _, err := team.Spawn(SpawnRequest{Name: name, ProfileID: "analyst", RunID: "run"}); err == nil {
			t.Errorf("the name %q was accepted", name)
		}
		_ = index
	}
	for _, name := range []string{"worker", "worker_1", "worker-2", "collector3"} {
		if _, err := team.Spawn(SpawnRequest{Name: name, ProfileID: "analyst", RunID: "run_" + name}); err != nil {
			t.Errorf("the name %q was refused: %v", name, err)
		}
	}
}

// TestTeammateCeilingHolds covers the bound on the teammate list.
func TestTeammateCeilingHolds(t *testing.T) {
	team := newTestTeam()
	spawned := 0
	for index := 0; index < maxTeammates+8; index++ {
		name := "worker" + string(rune('a'+index%26)) + string(rune('0'+index/26))
		if _, err := team.Spawn(SpawnRequest{Name: name, ProfileID: "analyst", RunID: "run"}); err == nil {
			spawned++
		}
	}
	if spawned > maxTeammates {
		t.Errorf("spawned %d teammates, the ceiling is %d", spawned, maxTeammates)
	}
}

// TestMessageIdentityIsContentAddressed is the deduplication contract: the same
// message sent twice is the same message. This is what makes a retry after a timeout
// safe rather than a second instruction.
func TestMessageIdentityIsContentAddressed(t *testing.T) {
	team := newTestTeam()
	if _, err := team.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatal(err)
	}
	first, duplicate, err := team.Send("lead", "worker", "brief", "Pruefe die Quelle.")
	if err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if duplicate {
		t.Error("the first send was reported as a duplicate")
	}
	second, duplicate, err := team.Send("lead", "worker", "brief", "Pruefe die Quelle.")
	if err != nil {
		t.Fatalf("the repeat send failed: %v", err)
	}
	if !duplicate {
		t.Error("an identical message was not recognised as a duplicate")
	}
	if first.ID != second.ID {
		t.Errorf("the identity is not content-addressed: %s then %s", first.ID, second.ID)
	}
	// Delivery happens once.
	delivered := team.Receive("worker")
	if len(delivered) != 1 {
		t.Fatalf("received %d messages, want 1", len(delivered))
	}
	if again := team.Receive("worker"); len(again) != 0 {
		t.Errorf("the same message was delivered again: %d", len(again))
	}
	// A different body is a different message, even with the same endpoints.
	if other, _, _ := team.Send("lead", "worker", "brief", "Andere Anweisung."); other.ID == first.ID {
		t.Error("two different bodies produced the same identity")
	}
	// The same body to a different recipient is a different message.
	if _, err := team.Spawn(SpawnRequest{Name: "worker2", ProfileID: "analyst", RunID: "run_2"}); err != nil {
		t.Fatal(err)
	}
	if toOther, _, _ := team.Send("lead", "worker2", "brief", "Pruefe die Quelle."); toOther.ID == first.ID {
		t.Error("the same body to a different recipient produced the same identity")
	}
}

// TestWorkersCanAddressEachOther covers agent-to-agent messaging: the recipient set
// is not restricted to the lead.
func TestWorkersCanAddressEachOther(t *testing.T) {
	team := newTestTeam()
	for _, name := range []string{"alpha", "beta"} {
		if _, err := team.Spawn(SpawnRequest{Name: name, ProfileID: "analyst", RunID: "run_" + name}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := team.Send("alpha", "beta", "handoff", "Ich habe Teil A fertig."); err != nil {
		t.Fatalf("worker-to-worker send failed: %v", err)
	}
	if got := team.Receive("beta"); len(got) != 1 || got[0].From != "alpha" {
		t.Fatalf("the message did not arrive from the worker: %+v", got)
	}
	// An unknown address is refused rather than silently dropped.
	if _, _, err := team.Send("lead", "ghost", "", "x"); err != ErrTeammateUnknown {
		t.Errorf("a message to an unknown teammate was accepted: %v", err)
	}
}

// TestUndeliveredMessagesAreNeverEvicted covers the bound that matters: the mailbox
// is capped, but capping it must not discard work that was never read.
func TestUndeliveredMessagesAreNeverEvicted(t *testing.T) {
	team := newTestTeam()
	if _, err := team.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatal(err)
	}
	// Fill past the ceiling with undelivered messages.
	accepted := 0
	for index := 0; index < maxMailboxMessages+20; index++ {
		if _, _, err := team.Send("lead", "worker", "t", strings.Repeat("x", index%50)+string(rune('a'+index%26))+"-"+string(rune('0'+index/26))); err == nil {
			accepted++
		}
	}
	if accepted > maxMailboxMessages {
		t.Errorf("the mailbox accepted %d messages, the ceiling is %d", accepted, maxMailboxMessages)
	}
	// Every accepted message must still be readable: none was silently dropped.
	delivered := team.Receive("worker")
	if len(delivered) != accepted {
		t.Errorf("%d messages were accepted but %d are readable", accepted, len(delivered))
	}
}

// TestTaskDependenciesBlockClaiming covers the dependency rule. A task whose
// dependency is unfinished cannot be claimed, and the board says so rather than
// pretending the task is available.
func TestTaskDependenciesBlockClaiming(t *testing.T) {
	team := newTestTeam()
	if _, err := team.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatal(err)
	}
	first, err := team.AddTask("Quelle beschaffen", nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := team.AddTask("Quelle auswerten", []string{first.ID})
	if err != nil {
		t.Fatal(err)
	}
	// A dependency on a task that does not exist would block forever, so it is
	// refused at creation.
	if _, err := team.AddTask("Verwaist", []string{"task_does_not_exist"}); err == nil {
		t.Error("a dependency on a nonexistent task was accepted")
	}

	if _, err := team.Claim(second.ID, "worker"); err != ErrTaskBlocked {
		t.Fatalf("a task with an unfinished dependency was claimable: %v", err)
	}
	blocked, _ := team.Status().taskByID(second.ID)
	if blocked.Status != BoardBlocked {
		t.Errorf("the blocked task reports %q, want %q", blocked.Status, BoardBlocked)
	}

	// Completing the dependency opens the successor.
	if _, err := team.Claim(first.ID, "worker"); err != nil {
		t.Fatal(err)
	}
	if _, err := team.UpdateTask("", first.ID, 2, BoardDone, "beschafft"); err != nil {
		t.Fatalf("completing the dependency failed: %v", err)
	}
	if _, err := team.Claim(second.ID, "worker"); err != nil {
		t.Errorf("the successor was still blocked after its dependency completed: %v", err)
	}
}

// TestTaskClaimIsExclusive covers the race the board exists to settle.
func TestTaskClaimIsExclusive(t *testing.T) {
	team := newTestTeam()
	for _, name := range []string{"alpha", "beta"} {
		if _, err := team.Spawn(SpawnRequest{Name: name, ProfileID: "analyst", RunID: "run_" + name}); err != nil {
			t.Fatal(err)
		}
	}
	task, _ := team.AddTask("Gemeinsame Aufgabe", nil)
	if _, err := team.Claim(task.ID, "alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := team.Claim(task.ID, "beta"); err != ErrTaskClaimed {
		t.Fatalf("a claimed task was reassigned: %v", err)
	}
	// Re-claiming by the owner is idempotent, not an error.
	if _, err := team.Claim(task.ID, "alpha"); err != nil {
		t.Errorf("the owner could not re-claim: %v", err)
	}
}

// TestTaskUpdateRejectsAStaleRevision covers optimistic concurrency control. Without
// it, a second writer silently overwrites the first.
func TestTaskUpdateRejectsAStaleRevision(t *testing.T) {
	team := newTestTeam()
	task, _ := team.AddTask("Aufgabe", nil)
	// The caller reads revision 1, then somebody else writes.
	updated, err := team.UpdateTask("", task.ID, 1, BoardInProgress, "")
	if err != nil {
		t.Fatalf("the first update failed: %v", err)
	}
	if updated.Revision != 2 {
		t.Errorf("the revision did not advance: %d", updated.Revision)
	}
	if _, err := team.UpdateTask("", task.ID, 1, BoardDone, ""); !strings.Contains(err.Error(), "changed since") {
		t.Fatalf("a stale write was accepted: %v", err)
	}
}

// TestTerminalTeammateStateIsFinal covers a status display that must not be able to
// go backwards, because a display that can is a display nobody can trust.
func TestTerminalTeammateStateIsFinal(t *testing.T) {
	team := newTestTeam()
	if _, err := team.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatal(err)
	}
	if err := team.SetStatus("worker", TeammateCompleted, ""); err != nil {
		t.Fatal(err)
	}
	if err := team.SetStatus("worker", TeammateActive, ""); err == nil {
		t.Error("a completed teammate was returned to active")
	}
}

// TestWaitObservesCancellation is the lifecycle gap this layer closes: the previous
// delegation blocked on a bare channel select, so a cancelled parent left its child
// running with nobody left to collect the result.
func TestWaitObservesCancellation(t *testing.T) {
	team := newTestTeam()
	if _, err := team.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatal(err)
	}
	if err := team.SetStatus("worker", TeammateActive, ""); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- team.Wait(ctx, "worker") }()

	select {
	case err := <-done:
		t.Fatalf("wait returned before cancellation: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Error("wait returned success after cancellation")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("wait did not observe the cancellation; this is the orphan defect")
	}

	// An already-terminal teammate is not waited for.
	if err := team.SetStatus("worker", TeammateCompleted, ""); err != nil {
		t.Fatal(err)
	}
	if err := team.Wait(context.Background(), "worker"); err != nil {
		t.Errorf("waiting on a completed teammate failed: %v", err)
	}
}

// TestInterruptIsNotCancel covers the distinction. A running child may be mid-tool,
// so the interrupt is cooperative and Cancel stays the hard stop.
func TestInterruptIsNotCancel(t *testing.T) {
	team := newTestTeam()
	if _, err := team.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatal(err)
	}
	if err := team.SetStatus("worker", TeammateActive, ""); err != nil {
		t.Fatal(err)
	}
	if err := team.Interrupt("", "worker", "Ziel hat sich geaendert"); err != nil {
		t.Fatalf("interrupt failed: %v", err)
	}
	requested, reason := team.InterruptRequested("worker")
	if !requested || reason != "Ziel hat sich geaendert" {
		t.Errorf("the interrupt was not recorded: %v %q", requested, reason)
	}
	// The status shows it is waiting, not dead.
	snapshot := team.Status()
	if teammate := snapshot.teammateByName("worker"); teammate == nil || teammate.Status != TeammateWaiting {
		t.Errorf("an interrupted teammate is not shown as waiting: %+v", teammate)
	}
	// A terminal teammate cannot be interrupted.
	if err := team.SetStatus("worker", TeammateCompleted, ""); err != nil {
		t.Fatal(err)
	}
	if err := team.Interrupt("", "worker", "zu spaet"); err == nil {
		t.Error("a completed teammate accepted an interrupt")
	}
}

// TestDisposeStopsTheRunAndDisposesOnce covers disposal semantics: the work must
// actually stop, not merely be forgotten.
func TestDisposeStopsTheRunAndDisposesOnce(t *testing.T) {
	var mu sync.Mutex
	cancelled := []string{}
	team := NewTeam("run_lead", func(runID string) error {
		mu.Lock()
		defer mu.Unlock()
		cancelled = append(cancelled, runID)
		return nil
	})
	if _, err := team.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatal(err)
	}
	if err := team.SetStatus("worker", TeammateActive, ""); err != nil {
		t.Fatal(err)
	}
	if err := team.Dispose("worker"); err != nil {
		t.Fatalf("dispose failed: %v", err)
	}
	mu.Lock()
	got := append([]string(nil), cancelled...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "run_1" {
		t.Errorf("disposal did not cancel the run: %v", got)
	}
	// The teammate is still visible with a terminal status: a status view that loses
	// an entry cannot explain what happened to it.
	if teammate := team.Status().teammateByName("worker"); teammate == nil || teammate.Status != TeammateDisposed {
		t.Errorf("a disposed teammate vanished from the record: %+v", teammate)
	}
}

// TestDisposeAllReleasesOwnedTasks covers what happens to shared work when the team
// goes away: a task owned by a disposed worker must not stay claimed by nobody.
func TestDisposeAllReleasesOwnedTasks(t *testing.T) {
	team := newTestTeam()
	if _, err := team.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatal(err)
	}
	task, _ := team.AddTask("Aufgabe", nil)
	if _, err := team.Claim(task.ID, "worker"); err != nil {
		t.Fatal(err)
	}
	team.DisposeAll()
	if !team.Disposed() {
		t.Error("the team does not report itself disposed")
	}
	released, _ := team.Status().taskByID(task.ID)
	if released.Owner != "" || released.Status != BoardOpen {
		t.Errorf("an owned task was not released on teardown: %+v", released)
	}
	// A disposed team refuses new work rather than recreating state nobody reads.
	if _, err := team.Spawn(SpawnRequest{Name: "late", ProfileID: "analyst", RunID: "run_2"}); err == nil {
		t.Error("a disposed team accepted a new teammate")
	}
	if _, _, err := team.Send("lead", "worker", "", "x"); err == nil {
		t.Error("a disposed team accepted a message")
	}
}

// TestStatusIsStableAcrossReads covers a display that must not reshuffle between
// polls.
func TestStatusIsStableAcrossReads(t *testing.T) {
	team := newTestTeam()
	for _, name := range []string{"zeta", "alpha", "mid"} {
		if _, err := team.Spawn(SpawnRequest{Name: name, ProfileID: "analyst", RunID: "run_" + name}); err != nil {
			t.Fatal(err)
		}
	}
	first, _ := json.Marshal(team.Status().Teammates)
	for index := 0; index < 20; index++ {
		again, _ := json.Marshal(team.Status().Teammates)
		if string(first) != string(again) {
			t.Fatalf("the status ordering changed between reads:\n%s\n%s", first, again)
		}
	}
	// And the order is deterministic rather than accidental.
	var names []string
	for _, teammate := range team.Status().Teammates {
		names = append(names, teammate.Name)
	}
	if strings.Join(names, ",") != "alpha,mid,zeta" {
		t.Errorf("teammates are not sorted by name: %v", names)
	}
}

// TestPersistenceRoundTrip covers cold resume: the state that survives a restart.
func TestPersistenceRoundTrip(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "team.json")

	original := newTestTeam()
	if _, err := original.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatal(err)
	}
	if err := original.SetStatus("worker", TeammateActive, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := original.Send("lead", "worker", "brief", "Kontext"); err != nil {
		t.Fatal(err)
	}
	task, _ := original.AddTask("Aufgabe", nil)
	if _, err := original.Claim(task.ID, "worker"); err != nil {
		t.Fatal(err)
	}
	if err := original.Save(path); err != nil {
		t.Fatalf("save failed: %v", err)
	}

	restored, err := LoadTeam(path, nil)
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if restored.Status().LeadRunID != "run_lead" {
		t.Error("the lead run id did not survive")
	}
	teammate := restored.Status().teammateByName("worker")
	if teammate == nil || teammate.Status != TeammateActive || teammate.RunID != "run_1" {
		t.Fatalf("the teammate did not survive the round trip: %+v", teammate)
	}
	// An undelivered message must still be undelivered after a restart, or a worker
	// would lose its instructions across a crash.
	if pending := restored.Peek("worker"); len(pending) != 1 {
		t.Errorf("the undelivered message did not survive: %d", len(pending))
	}
	boardTask, _ := restored.Status().taskByID(task.ID)
	if boardTask.Owner != "worker" || boardTask.Status != BoardClaimed {
		t.Errorf("the board did not survive: %+v", boardTask)
	}
}
