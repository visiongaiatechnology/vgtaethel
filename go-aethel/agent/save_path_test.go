package agent

// SAVE PATH BREAKDOWN
//
// saveLocked runs while the engine holds its state lock, so everything it does is
// time a reader waits. Before changing the locking discipline this measures where
// that time actually goes: the defensive clone, the JSON encoding, and the sealed
// write. Optimising the wrong phase is the failure mode this benchmark exists to
// prevent.

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"go-aethel/security"
)

func seededEngine(b testing.TB, runs int, turns int) *RunEngine {
	b.Helper()
	engine := NewRunEngine(filepath.Join(b.TempDir(), "runs.json"))
	for index := 0; index < runs; index++ {
		run, err := engine.Create(CreateRunRequest{
			Objective: fmt.Sprintf("Lauf %d", index),
			ProfileID: "researcher", Mode: "chat_agent",
		})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := engine.UpdateAgentProgress(run.ID, messageHistory(turns, 6*1024), turns, "partial"); err != nil {
			b.Fatal(err)
		}
	}
	return engine
}

// TestSavePathBreakdown reports how the in-lock save time splits between the
// defensive clone, the encoding and the durable write.
func TestSavePathBreakdown(t *testing.T) {
	if testing.Short() {
		t.Skip("timing breakdown skipped in short mode")
	}
	engine := seededEngine(t, 60, 20)

	// Phase 1: the defensive clone of every run.
	cloneStart := time.Now()
	list := make([]AgentRun, 0, len(engine.runs))
	for _, run := range engine.runs {
		list = append(list, cloneRun(run))
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
	cloneElapsed := time.Since(cloneStart)

	// Phase 2: encoding.
	encodeStart := time.Now()
	data, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	encodeElapsed := time.Since(encodeStart)

	// Phase 3: the sealed write.
	path := filepath.Join(t.TempDir(), "probe.sealed")
	writeStart := time.Now()
	if err := security.WriteSealedFile(path, data); err != nil {
		t.Fatal(err)
	}
	writeElapsed := time.Since(writeStart)

	total := cloneElapsed + encodeElapsed + writeElapsed
	t.Logf("engine file: %d bytes | clone %s (%.0f%%), encode %s (%.0f%%), sealed write %s (%.0f%%) | total %s",
		len(data),
		cloneElapsed, percent(cloneElapsed, total),
		encodeElapsed, percent(encodeElapsed, total),
		writeElapsed, percent(writeElapsed, total),
		total)

	if cloneElapsed > encodeElapsed+writeElapsed {
		t.Fatalf("the defensive clone costs more than encoding and writing together (%s); it is pure in-lock overhead", cloneElapsed)
	}
}

func percent(part, total time.Duration) float64 {
	if total <= 0 {
		return 0
	}
	return float64(part) / float64(total) * 100
}

// BenchmarkEncodeEngineState measures the in-memory encoding alone, without any
// disk I/O, so a change to the encoding can be judged on its own.
func BenchmarkEncodeEngineState(b *testing.B) {
	engine := seededEngine(b, 60, 20)
	b.ResetTimer()
	for iteration := 0; iteration < b.N; iteration++ {
		list := make([]AgentRun, 0, len(engine.runs))
		for _, run := range engine.runs {
			list = append(list, cloneRun(run))
		}
		sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
		if _, err := json.Marshal(list); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkEncodeEngineStateWithoutClone measures the same encoding when the
// defensive copy is skipped. The engine holds its write lock for the whole save,
// so nothing can mutate the state the encoder reads.
func BenchmarkEncodeEngineStateWithoutClone(b *testing.B) {
	engine := seededEngine(b, 60, 20)
	b.ResetTimer()
	for iteration := 0; iteration < b.N; iteration++ {
		list := make([]AgentRun, 0, len(engine.runs))
		for _, run := range engine.runs {
			list = append(list, run)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
		if _, err := json.Marshal(list); err != nil {
			b.Fatal(err)
		}
	}
}
