package agent

// RUN PERSISTENCE SCALING
//
// Every agent turn writes the durable run state several times: the inference
// bookkeeping, the message history, the appended tool steps and each verified
// step all persist. The writer serialises the WHOLE engine — every run, every
// message, every trace entry — so the cost of one turn is proportional to the
// accumulated history unless that history is bounded.
//
// A VGT Code run is the worst case: reading a source file puts its contents into
// a tool result, that result becomes a durable message, and every later write
// re-serialises it. These benchmarks make the property measurable instead of
// assumed, and they exist because the equivalent measurement on the intelligence
// store found a quadratic ingest path.

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func benchmarkRunEngine(b testing.TB) (*RunEngine, AgentRun) {
	b.Helper()
	engine := NewRunEngine(filepath.Join(b.TempDir(), "runs.json"))
	run, err := engine.Create(CreateRunRequest{
		Objective: "Prüfe den Ordner und berichte das Ergebnis",
		ProfileID: "researcher", Mode: "chat_agent", MaxAgentTurns: maximumAgentTurns,
		Steps: []RunStep{{Kind: RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		b.Fatalf("Create failed: %v", err)
	}
	if _, err := engine.Start(run.ID); err != nil {
		b.Fatalf("Start failed: %v", err)
	}
	return engine, run
}

// toolResultMessage builds a durable message shaped like a real tool result:
// a source file body, which is what makes a coding run's history large.
func toolResultMessage(index, fileBytes int) json.RawMessage {
	body := make([]byte, fileBytes)
	for position := range body {
		body[position] = byte('a' + position%26)
	}
	encoded, err := json.Marshal(map[string]string{
		"role":    "tool",
		"content": fmt.Sprintf("file-%03d.go:\n%s", index, string(body)),
	})
	if err != nil {
		panic(err)
	}
	return encoded
}

func messageHistory(turns, fileBytes int) []json.RawMessage {
	messages := make([]json.RawMessage, 0, turns*2)
	for index := 0; index < turns; index++ {
		messages = append(messages, json.RawMessage(fmt.Sprintf(`{"role":"user","content":"turn %d"}`, index)))
		messages = append(messages, toolResultMessage(index, fileBytes))
	}
	return messages
}

// BenchmarkUpdateAgentProgress measures one durable turn write against histories
// of increasing size. This is the cost paid several times per agent turn.
func BenchmarkUpdateAgentProgress(b *testing.B) {
	for _, turns := range []int{2, 20, 80} {
		b.Run(fmt.Sprintf("turns_%d", turns), func(b *testing.B) {
			engine, run := benchmarkRunEngine(b)
			history := messageHistory(turns, 64*1024)
			if _, err := engine.UpdateAgentProgress(run.ID, history, 1, "partial"); err != nil {
				b.Fatal(err)
			}
			b.ResetTimer()
			for iteration := 0; iteration < b.N; iteration++ {
				if _, err := engine.UpdateAgentProgress(run.ID, history, iteration+2, "partial"); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkUpdateAgentProgressAcrossRuns measures the same write when the engine
// also holds completed runs, which is the state of a long-lived installation.
func BenchmarkUpdateAgentProgressAcrossRuns(b *testing.B) {
	for _, historyRuns := range []int{0, 25, 100} {
		b.Run(fmt.Sprintf("other_runs_%d", historyRuns), func(b *testing.B) {
			engine, run := benchmarkRunEngine(b)
			for index := 0; index < historyRuns; index++ {
				other, err := engine.Create(CreateRunRequest{
					Objective: fmt.Sprintf("Abgeschlossener Lauf %d", index),
					ProfileID: "researcher", Mode: "chat_agent",
				})
				if err != nil {
					b.Fatal(err)
				}
				if _, err := engine.UpdateAgentProgress(other.ID, messageHistory(10, 32*1024), 3, "done"); err != nil {
					b.Fatal(err)
				}
			}
			history := messageHistory(20, 64*1024)
			b.ResetTimer()
			for iteration := 0; iteration < b.N; iteration++ {
				if _, err := engine.UpdateAgentProgress(run.ID, history, iteration+2, "partial"); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// durableHistoryBytes reports the size of the conversation the engine persists.
func durableHistoryBytes(run AgentRun) int {
	total := 0
	for _, message := range run.AgentMessages {
		total += len(message)
	}
	return total
}

// TestDurableHistoryDoesNotScaleWithTurnCount is the property that decides
// whether a long coding session survives.
//
// A tool result is clamped to 6000 runes, so a realistic message is a few
// kilobytes. What matters is not the size of one message but whether the durable
// conversation keeps growing: every write serialises all of it, several times per
// turn, so an unbounded history makes each turn progressively more expensive.
func TestDurableHistoryDoesNotScaleWithTurnCount(t *testing.T) {
	engine, run := benchmarkRunEngine(t)
	const toolResultBytes = 6 * 1024

	var shortSession, longSession int
	for turn := 0; turn < 60; turn++ {
		history := messageHistory(turn+1, toolResultBytes)
		updated, err := engine.UpdateAgentProgress(run.ID, history, turn+1, "partial")
		if err != nil {
			t.Fatalf("turn %d failed: %v", turn, err)
		}
		switch turn {
		case 14:
			shortSession = durableHistoryBytes(updated)
		case 59:
			longSession = durableHistoryBytes(updated)
		}
	}

	t.Logf("durable history: %d bytes after 15 turns, %d bytes after 60 turns", shortSession, longSession)
	if shortSession == 0 || longSession == 0 {
		t.Fatal("the measurement did not run")
	}
	if longSession > shortSession*2 {
		t.Fatalf("the durable history grew from %d to %d bytes over four times the turns; every write re-serialises the whole session", shortSession, longSession)
	}
	if longSession > 512*1024 {
		t.Fatalf("the durable history holds %d bytes for one run", longSession)
	}
}

// TestDurableHistoryKeepsTheWorkingWindow guards the other direction: bounding
// the persisted conversation must not starve the agent. The stored window is
// exactly the window the model works from, so it must still carry the recent
// exchange together with its tool results.
func TestDurableHistoryKeepsTheWorkingWindow(t *testing.T) {
	engine, run := benchmarkRunEngine(t)
	history := messageHistory(30, 6*1024)
	updated, err := engine.UpdateAgentProgress(run.ID, history, 30, "partial")
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.AgentMessages) < 4 {
		t.Fatalf("the stored window holds only %d messages; the agent would lose its working context", len(updated.AgentMessages))
	}
	// The newest message must survive: it is what the next turn reasons about.
	last := string(updated.AgentMessages[len(updated.AgentMessages)-1])
	if !strings.Contains(last, "turn 29") && !strings.Contains(last, "file-029") {
		t.Fatalf("the newest message was dropped from the stored window: %.120s", last)
	}
	if run.Continuity.Tier == "" {
		t.Fatal("the run has no cognitive tier, so the working window cannot be sized")
	}
}

// TestDurableHistoryStaysAPIValid keeps the stored window loadable. A provider
// rejects a conversation whose first message is a tool result, because that
// result has no matching tool call, so compaction must never produce that shape.
func TestDurableHistoryStaysAPIValid(t *testing.T) {
	engine, run := benchmarkRunEngine(t)
	for turn := 0; turn < 30; turn++ {
		history := messageHistory(turn+1, 6*1024)
		updated, err := engine.UpdateAgentProgress(run.ID, history, turn+1, "partial")
		if err != nil {
			t.Fatal(err)
		}
		if len(updated.AgentMessages) == 0 {
			t.Fatalf("turn %d stored an empty conversation", turn)
		}
		var envelope struct {
			Role string `json:"role"`
		}
		if err := json.Unmarshal(updated.AgentMessages[0], &envelope); err != nil {
			t.Fatalf("turn %d stored an unreadable first message: %v", turn, err)
		}
		if envelope.Role == "tool" {
			t.Fatalf("turn %d stored a conversation that starts with an orphaned tool result", turn)
		}
	}
}

// TestCompletedRunKeepsABoundedHistory covers the other write path: a run that
// finishes must not persist an unbounded session either.
func TestCompletedRunKeepsABoundedHistory(t *testing.T) {
	engine, run := benchmarkRunEngine(t)
	history := messageHistory(50, 6*1024)
	completed, err := engine.CompleteAgent(run.ID, "Fertig.", history)
	if err != nil {
		t.Fatalf("CompleteAgent failed: %v", err)
	}
	if size := durableHistoryBytes(completed); size > 512*1024 {
		t.Fatalf("a completed run persisted %d bytes of conversation", size)
	}
	if completed.FinalReport == "" {
		t.Fatal("the completed run lost its report")
	}
}

// TestEngineWriteDoesNotBlockReaders is the concurrency contract: persistence
// happens several times per agent turn, and the Run Center polls the same engine.
// A reader must not wait for a full sealed write of the whole engine.
//
// The engine persists while holding its state lock, so a reader arriving during a
// write waits for it. That is bounded only if the engine file is bounded, which is
// why the durable history is compacted. This measures the worst observed stall
// instead of trusting the design.
func TestEngineWriteDoesNotBlockReaders(t *testing.T) {
	engine, run := benchmarkRunEngine(t)
	// Model a long-lived installation: many runs, each with a working history.
	for index := 0; index < 60; index++ {
		other, err := engine.Create(CreateRunRequest{
			Objective: fmt.Sprintf("Abgeschlossener Lauf %d", index),
			ProfileID: "researcher", Mode: "chat_agent",
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := engine.UpdateAgentProgress(other.ID, messageHistory(20, 6*1024), 4, "done"); err != nil {
			t.Fatal(err)
		}
	}
	history := messageHistory(20, 6*1024)
	if _, err := engine.UpdateAgentProgress(run.ID, history, 1, "partial"); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for turn := 2; ; turn++ {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := engine.UpdateAgentProgress(run.ID, history, turn, "partial"); err != nil {
				return
			}
		}
	}()

	worst := time.Duration(0)
	for attempt := 0; attempt < 200; attempt++ {
		start := time.Now()
		if _, found := engine.Get(run.ID); !found {
			close(stop)
			<-writerDone
			t.Fatalf("read %d lost the run", attempt)
		}
		if elapsed := time.Since(start); elapsed > worst {
			worst = elapsed
		}
	}
	close(stop)
	<-writerDone

	t.Logf("worst reader stall while the engine was writing: %s (engine holds 61 runs, bound %s)", worst, readerStallBound)
	if worst > readerStallBound {
		t.Fatalf("a reader stalled for %s behind a full-engine write (bound %s)", worst, readerStallBound)
	}
}
