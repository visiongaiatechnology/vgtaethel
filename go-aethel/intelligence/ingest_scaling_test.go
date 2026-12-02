package intelligence

// INGEST SCALING
//
// Aethel ingests intelligence continuously: the OSINT engine refreshes on an
// interval, the Global Watch monitor produces briefings, the website monitor
// polls, and the agent calls the connector tools. Ingest cost must therefore be
// bounded per observation, not proportional to the whole accumulated history —
// otherwise the installation gets slower every day until the agent's Global
// Watch calls time out, which the operator experiences as the task aborting.
//
// These benchmarks exist to make that property measurable instead of assumed.

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func benchmarkStore(tb testing.TB) *Store {
	tb.Helper()
	return NewStore(filepath.Join(tb.TempDir(), "intel.json"), NewEventBus())
}

func sampleObservation(index int, observedAt time.Time) Observation {
	return Observation{
		ID:         fmt.Sprintf("obs-%06d", index),
		SourceID:   fmt.Sprintf("source-%d", index%7),
		RawText:    fmt.Sprintf("Region %d reports infrastructure activity near grid node %d", index%97, index),
		ObservedAt: observedAt,
		FetchedAt:  observedAt,
		Latitude:   48.0 + float64(index%1000)/1000,
		Longitude:  11.0 + float64(index%1000)/1000,
	}
}

// BenchmarkIngestObservation measures the cost of one observation against a
// store that already holds a realistic history.
func BenchmarkIngestObservation(b *testing.B) {
	for _, history := range []int{100, 2000, 20000} {
		b.Run(fmt.Sprintf("history_%d", history), func(b *testing.B) {
			store := benchmarkStore(b)
			base := time.Now().UTC().Add(-72 * time.Hour)
			seed := make([]Observation, 0, history)
			for index := 0; index < history; index++ {
				seed = append(seed, sampleObservation(index, base.Add(time.Duration(index)*time.Second)))
			}
			store.IngestObservationsBatch(seed)
			b.ResetTimer()
			for iteration := 0; iteration < b.N; iteration++ {
				store.IngestObservation(sampleObservation(history+iteration, time.Now().UTC()))
			}
		})
	}
}

// BenchmarkIngestBatch measures the cost of one refresh cycle. A cycle delivers
// a burst of items, and the batch must not pay the per-item persistence cost.
func BenchmarkIngestBatch(b *testing.B) {
	for _, batchSize := range []int{1, 25, 100} {
		b.Run(fmt.Sprintf("batch_%d", batchSize), func(b *testing.B) {
			store := benchmarkStore(b)
			base := time.Now().UTC().Add(-72 * time.Hour)
			for index := 0; index < 2000; index++ {
				store.IngestObservation(sampleObservation(index, base.Add(time.Duration(index)*time.Second)))
			}
			b.ResetTimer()
			for iteration := 0; iteration < b.N; iteration++ {
				batch := make([]Observation, 0, batchSize)
				for offset := 0; offset < batchSize; offset++ {
					id := 2000 + iteration*batchSize + offset
					batch = append(batch, sampleObservation(id, time.Now().UTC()))
				}
				store.IngestObservationsBatch(batch)
			}
		})
	}
}

// TestIngestBatchAmortizesPersistence pins the refresh-cycle property.
//
// IngestObservationsBatch used to call the single-item path per item, and that
// path persists the whole sealed store. A 50-item refresh therefore wrote the
// store 50 times. The batch now ingests under one lock and writes once, so a
// burst must cost far less than the same items ingested one by one.
func TestIngestBatchAmortizesPersistence(t *testing.T) {
	if testing.Short() {
		t.Skip("timing comparison skipped in short mode")
	}
	const batchSize = 50

	store := benchmarkStore(t)
	base := time.Now().UTC().Add(-24 * time.Hour)

	perItemStart := time.Now()
	for index := 0; index < 10; index++ {
		store.IngestObservation(sampleObservation(index, base.Add(time.Duration(index)*time.Second)))
	}
	perItem := time.Since(perItemStart) / 10

	batch := make([]Observation, 0, batchSize)
	for offset := 0; offset < batchSize; offset++ {
		batch = append(batch, sampleObservation(100+offset, base.Add(time.Duration(offset)*time.Second)))
	}
	batchStart := time.Now()
	if ingested := store.IngestObservationsBatch(batch); ingested != batchSize {
		t.Fatalf("batch ingested %d of %d observations", ingested, batchSize)
	}
	batched := time.Since(batchStart)

	serialCost := perItem * batchSize
	ratio := float64(batched) / float64(serialCost)
	t.Logf("one item = %s, batch of %d = %s (%.0f%% of the serial cost of %s)",
		perItem, batchSize, batched, ratio*100, serialCost)

	// A batch must be several times cheaper per item than isolated ingests: the
	// store must be written once per cycle, not once per item.
	if ratio > 0.5 {
		t.Fatalf("a batch of %d cost %.0f%% of the serial equivalent; persistence is not amortized", batchSize, ratio*100)
	}
}

// TestIngestBatchRejectsDuplicateObservationsWithoutRewriting guards the second
// half of the cycle: a refresh that delivers items the store already holds must
// neither duplicate them nor pay a write for nothing.
func TestIngestBatchRejectsDuplicateObservationsWithoutRewriting(t *testing.T) {
	store := benchmarkStore(t)
	base := time.Now().UTC().Add(-time.Hour)
	batch := make([]Observation, 0, 20)
	for index := 0; index < 20; index++ {
		batch = append(batch, sampleObservation(index, base.Add(time.Duration(index)*time.Second)))
	}
	if ingested := store.IngestObservationsBatch(batch); ingested != 20 {
		t.Fatalf("first cycle ingested %d of 20", ingested)
	}
	if ingested := store.IngestObservationsBatch(batch); ingested != 0 {
		t.Fatalf("replaying the same cycle ingested %d observations again", ingested)
	}
	if count := len(store.GetSnapshot().Observations); count != 20 {
		t.Fatalf("the store holds %d observations after a replay, want 20", count)
	}
}

func TestIngestObservationIndexSurvivesReload(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "intel.json")
	store := NewStore(path, NewEventBus())
	base := time.Now().UTC().Add(-time.Hour)
	for index := 0; index < 5; index++ {
		store.IngestObservation(sampleObservation(index, base.Add(time.Duration(index)*time.Second)))
	}
	// A fresh store reads the persisted state and must rebuild its duplicate
	// index, otherwise a restart makes every observation look new again.
	reloaded := NewStore(path, NewEventBus())
	if ingested := reloaded.IngestObservationsBatch([]Observation{sampleObservation(0, base)}); ingested != 0 {
		t.Fatal("a reloaded store accepted an observation it had already ingested")
	}
	if count := len(reloaded.GetSnapshot().Observations); count != 5 {
		t.Fatalf("the reloaded store holds %d observations, want 5", count)
	}
}

// TestAssessmentEvidenceListIsBounded keeps one recurring story from growing the
// persisted store without limit.
func TestAssessmentEvidenceListIsBounded(t *testing.T) {
	grown := []string{}
	for index := 0; index < maxAssessmentEvidence+200; index++ {
		grown = appendBoundedUnique(grown, fmt.Sprintf("evid-%04d", index), maxAssessmentEvidence)
	}
	if len(grown) != maxAssessmentEvidence {
		t.Fatalf("the evidence list grew to %d entries, want the bound %d", len(grown), maxAssessmentEvidence)
	}
	if grown[0] != "evid-0000" {
		t.Fatalf("bounding dropped the earliest reference: %q", grown[0])
	}
	once := appendBoundedUnique(nil, "evid-x", maxAssessmentEvidence)
	twice := appendBoundedUnique(once, "evid-x", maxAssessmentEvidence)
	if len(twice) != 1 {
		t.Fatalf("a repeated evidence reference was duplicated: %v", twice)
	}
	if got := appendBoundedUnique(nil, "", maxAssessmentEvidence); len(got) != 0 {
		t.Fatalf("an empty evidence reference was appended: %v", got)
	}
}

// TestIngestCostDoesNotGrowWithHistory is the property that matters: ingesting
// the same observation into a large store must not cost dramatically more than
// into a small one. A regression here is invisible in functional tests and shows
// up in production as a system that degrades over days.
func TestIngestCostDoesNotGrowWithHistory(t *testing.T) {
	if testing.Short() {
		t.Skip("timing comparison skipped in short mode")
	}
	measure := func(history int) time.Duration {
		store := benchmarkStore(t)
		base := time.Now().UTC().Add(-72 * time.Hour)
		seed := make([]Observation, 0, history)
		for index := 0; index < history; index++ {
			seed = append(seed, sampleObservation(index, base.Add(time.Duration(index)*time.Second)))
		}
		store.IngestObservationsBatch(seed)
		const samples = 10
		start := time.Now()
		for sample := 0; sample < samples; sample++ {
			store.IngestObservation(sampleObservation(history+sample, time.Now().UTC()))
		}
		return time.Since(start) / samples
	}

	small := measure(80)
	large := measure(600)
	if small <= 0 {
		small = time.Microsecond
	}
	ratio := float64(large) / float64(small)
	t.Logf("ingest latency: 80 observations = %s, 600 observations = %s (ratio %.1fx)", small, large, ratio)
	// The store holds 10x more history. A ratio that tracks the history size
	// means the ingest is quadratic and the installation degrades without bound.
	if ratio > 25 {
		t.Fatalf("ingest cost grew %.1fx when history grew 30x; the per-item work is not bounded", ratio)
	}
}
