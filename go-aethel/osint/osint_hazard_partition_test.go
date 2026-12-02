// STATUS: DIAMANT VGT SUPREME
package osint

import (
	"fmt"
	"testing"
	"time"

	"go-aethel/intelligence"
)

func TestCapOSINTEventsByHazardPartitionPreservesHazardsUnderNewsFlood(t *testing.T) {
	now := time.Now().UTC()
	var events []intelligence.OSINTEvent
	for i := 0; i < 220; i++ {
		events = append(events, intelligence.OSINTEvent{
			ID:        fmt.Sprintf("news-%03d", i),
			Source:    "Reuters",
			Title:     fmt.Sprintf("Market brief %d", i),
			Timestamp: now.Add(-time.Duration(i) * time.Minute),
		})
	}
	events = append(events,
		intelligence.OSINTEvent{
			ID:        "quake-1",
			Source:    "usgs-earthquakes",
			Title:     "[EARTHQUAKE] M 5.4 - Offshore Kamchatka",
			Timestamp: now.Add(-4 * time.Hour),
		},
		intelligence.OSINTEvent{
			ID:        "volcano-1",
			Source:    "nasa-eonet-volcanoes",
			Title:     "[VOLCANO] Mount Etna Eruption",
			Timestamp: now.Add(-5 * time.Hour),
		},
	)

	kept := capOSINTEventsByHazardPartition(events, 200, 100)
	if len(kept) != 202 {
		t.Fatalf("kept count = %d, want 202 (200 news + 2 hazards)", len(kept))
	}
	var hasQuake, hasVolcano bool
	for _, ev := range kept {
		if ev.ID == "quake-1" {
			hasQuake = true
		}
		if ev.ID == "volcano-1" {
			hasVolcano = true
		}
	}
	if !hasQuake || !hasVolcano {
		t.Fatalf("natural hazards evicted by news flood: quake=%v volcano=%v", hasQuake, hasVolcano)
	}
}
