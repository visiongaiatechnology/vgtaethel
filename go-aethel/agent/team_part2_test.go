package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestLoadRefusesAFutureVersion covers forward compatibility. Guessing at a newer
// format would silently lose workers the operator believes are running.
func TestLoadRefusesAFutureVersion(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "team.json")
	payload := map[string]interface{}{"version": teamStateVersion + 1, "lead_run_id": "r"}
	encoded, _ := json.Marshal(payload)
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTeam(path, nil); err == nil {
		t.Error("a state file from a newer version was accepted")
	}
}

// TestLoadReappliesBounds covers the stored file being untrusted input. A
// hand-edited state must not become unbounded memory.
func TestLoadReappliesBounds(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "team.json")

	teammates := make([]map[string]interface{}, 0, 200)
	for index := 0; index < 200; index++ {
		teammates = append(teammates, map[string]interface{}{
			"name":    "w" + string(rune('a'+index%26)) + string(rune('0'+index/26)),
			"run_id":  "r",
			"status":  string(TeammateActive),
			"profile": "analyst",
			"spawned": time.Now().UTC(),
			"updated": time.Now().UTC(),
		})
	}
	payload := map[string]interface{}{
		"version":   teamStateVersion,
		"teammates": teammates,
		"messages":  []map[string]interface{}{{"id": "x", "from": "lead", "to": "w", "body": strings.Repeat("y", 100000)}},
	}
	encoded, _ := json.Marshal(payload)
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	team, err := LoadTeam(path, nil)
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if got := len(team.Status().Teammates); got > maxTeammates {
		t.Errorf("the loaded team holds %d teammates, the ceiling is %d", got, maxTeammates)
	}
	for _, message := range team.Peek("w") {
		if len([]rune(message.Body)) > maxMessageBodyRunes {
			t.Errorf("an oversized message body survived the load: %d runes", len([]rune(message.Body)))
		}
	}
}

// TestConcurrentSendsDoNotDuplicateOrRace covers the mailbox under concurrent use,
// which is how it is actually reached: several workers reporting at once.
func TestConcurrentSendsDoNotDuplicateOrRace(t *testing.T) {
	team := newTestTeam()
	if _, err := team.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatal(err)
	}
	var waitGroup sync.WaitGroup
	for index := 0; index < 32; index++ {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			// Every goroutine sends the same message: exactly one must survive.
			_, _, _ = team.Send("lead", "worker", "t", "identisch")
		}()
	}
	waitGroup.Wait()

	if pending := team.Peek("worker"); len(pending) != 1 {
		t.Errorf("a concurrent identical send produced %d messages, want 1", len(pending))
	}
}

// TestRenderStatusIsReadable covers the operator-facing rendering, including the
// cases that make a status view useless: an empty team and a missing owner.
func TestRenderStatusIsReadable(t *testing.T) {
	empty := newTestTeam().RenderStatus()
	if !strings.Contains(empty, "keine Teammitglieder") {
		t.Errorf("an empty team does not explain itself: %q", empty)
	}

	team := newTestTeam()
	if _, err := team.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := team.AddTask("Niemandem zugewiesen", nil); err != nil {
		t.Fatal(err)
	}
	rendered := team.RenderStatus()
	for _, expected := range []string{"TEAM_STATUS", "worker", "spawning", "run_1", "niemand"} {
		if !strings.Contains(rendered, expected) {
			t.Errorf("the status rendering is missing %q:\n%s", expected, rendered)
		}
	}
}

// ── test helpers ───────────────────────────────────────────────────────────

func (s TeamSnapshot) teammateByName(name string) *Teammate {
	for index := range s.Teammates {
		if s.Teammates[index].Name == name {
			return &s.Teammates[index]
		}
	}
	return nil
}

func (s TeamSnapshot) taskByID(id string) (BoardTask, bool) {
	for _, task := range s.Tasks {
		if task.ID == id {
			return task, true
		}
	}
	return BoardTask{}, false
}

// TestAMemberCannotMessageItself covers a rule that is not a formality: a worker that
// could address itself could fill the mailbox with its own output in a loop.
func TestAMemberCannotMessageItself(t *testing.T) {
	team := newTestTeam()
	if _, err := team.Spawn(SpawnRequest{Name: "worker", ProfileID: "analyst", RunID: "run_1"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := team.Send("worker", "worker", "notiz", "an mich selbst"); err != ErrSelfMessage {
		t.Fatalf("a self-addressed message was accepted: %v", err)
	}
}

// TestInterruptIsLeadOnly covers the authority boundary. A worker that could interrupt
// its peers could stop work it does not own.
func TestInterruptIsLeadOnly(t *testing.T) {
	team := newTestTeam()
	for _, name := range []string{"alpha", "beta"} {
		if _, err := team.Spawn(SpawnRequest{Name: name, ProfileID: "analyst", RunID: "run_" + name}); err != nil {
			t.Fatal(err)
		}
		if err := team.SetStatus(name, TeammateActive, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := team.Interrupt("alpha", "beta", "ich uebernehme"); err != ErrLeadOnlyAction {
		t.Fatalf("a worker interrupted a peer: %v", err)
	}
	// The lead may, named or implicit.
	if err := team.Interrupt("lead", "beta", "abbruch"); err != nil {
		t.Fatalf("the lead could not interrupt: %v", err)
	}
}

// TestTaskMutationRequiresOwnerOrLead covers the rule that keeps a board describing who
// did what. Without it any worker could complete another worker task.
func TestTaskMutationRequiresOwnerOrLead(t *testing.T) {
	team := newTestTeam()
	for _, name := range []string{"alpha", "beta"} {
		if _, err := team.Spawn(SpawnRequest{Name: name, ProfileID: "analyst", RunID: "run_" + name}); err != nil {
			t.Fatal(err)
		}
	}
	task, _ := team.AddTask("Aufgabe", nil)
	if _, err := team.Claim(task.ID, "alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := team.UpdateTask("beta", task.ID, 2, BoardDone, "von beta erledigt"); err != ErrTaskUnauthorized {
		t.Fatalf("a non-owner mutated a task: %v", err)
	}
	// The owner may, and so may the lead.
	if _, err := team.UpdateTask("alpha", task.ID, 2, BoardInProgress, ""); err != nil {
		t.Fatalf("the owner could not update: %v", err)
	}
	if _, err := team.UpdateTask("lead", task.ID, 3, BoardDone, "abgenommen"); err != nil {
		t.Fatalf("the lead could not update: %v", err)
	}
}

// TestPerRecipientCeilingProtectsTheOtherInboxes covers the bound a global cap alone
// does not provide: one noisy sender must not be able to starve every other worker.
func TestPerRecipientCeilingProtectsTheOtherInboxes(t *testing.T) {
	team := newTestTeam()
	for _, name := range []string{"loud", "quiet"} {
		if _, err := team.Spawn(SpawnRequest{Name: name, ProfileID: "analyst", RunID: "run_" + name}); err != nil {
			t.Fatal(err)
		}
	}
	// Fill one inbox past its ceiling with distinct bodies.
	for index := 0; index < maxPendingPerRecipient+20; index++ {
		body := "nachricht-" + string(rune('a'+index%26)) + "-" + string(rune('0'+index/26))
		_, _, _ = team.Send("lead", "loud", "t", body)
	}
	// The quiet worker must still be addressable.
	if _, _, err := team.Send("lead", "quiet", "t", "wichtig"); err != nil {
		t.Fatalf("a saturated inbox starved another recipient: %v", err)
	}
	if pending := team.Peek("quiet"); len(pending) != 1 {
		t.Errorf("the quiet worker holds %d messages, want 1", len(pending))
	}
	// And the loud inbox is bounded.
	if pending := team.Peek("loud"); len(pending) > maxPendingPerRecipient {
		t.Errorf("an inbox holds %d messages, the ceiling is %d", len(pending), maxPendingPerRecipient)
	}
}

// TestReassignIsLeadOnly covers the one board action claiming cannot express.
func TestReassignIsLeadOnly(t *testing.T) {
	team := newTestTeam()
	for _, name := range []string{"alpha", "beta"} {
		if _, err := team.Spawn(SpawnRequest{Name: name, ProfileID: "analyst", RunID: "run_" + name}); err != nil {
			t.Fatal(err)
		}
	}
	created, _ := team.AddTask("Aufgabe", nil)
	// The revision is read after the claim, not before: AddTask returns revision 1 and
	// Claim advances it, so holding the pre-claim value would compare against a number
	// the board has already moved past.
	claimed, err := team.Claim(created.ID, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := team.Reassign("beta", created.ID, "beta"); err != ErrLeadOnlyAction {
		t.Fatalf("a worker reassigned a task: %v", err)
	}
	reassigned, err := team.Reassign("lead", created.ID, "beta")
	if err != nil {
		t.Fatalf("the lead could not reassign: %v", err)
	}
	if reassigned.Owner != "beta" {
		t.Errorf("the task owner is %q after reassignment", reassigned.Owner)
	}
	if reassigned.Revision != claimed.Revision+1 {
		t.Errorf("reassignment did not advance the revision: %d, want %d", reassigned.Revision, claimed.Revision+1)
	}
	// Persistence carries the requester rules across a restart.
	if _, err := team.Reassign("lead", created.ID, "ghost"); err != ErrTeammateUnknown {
		t.Errorf("reassignment to an unknown teammate was accepted: %v", err)
	}
}
