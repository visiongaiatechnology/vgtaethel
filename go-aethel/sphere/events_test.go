// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/events_test.go
// Purpose: Tests for the typed Sphere event bus (SPH-015 / SPH-016).

package sphere

import (
	"testing"
	"time"
)

func TestPublishStampsEnvelope(t *testing.T) {
	bus := NewEventBus(8)

	event := bus.Publish(KernelEvent{Type: EventObjectCreated, ObjectID: "DOC-1"})

	if event.Seq != 1 {
		t.Fatalf("first event seq = %d, want 1", event.Seq)
	}
	if event.ID == "" {
		t.Fatal("published event has no ID")
	}
	if event.SchemaVersion != EventSchemaVersion {
		t.Fatalf("schema version = %d, want %d", event.SchemaVersion, EventSchemaVersion)
	}
	if event.Timestamp.IsZero() {
		t.Fatal("published event has no timestamp")
	}
	if got := bus.Latest(); got != 1 {
		t.Fatalf("latest seq = %d, want 1", got)
	}
}

func TestSubscribeReceivesLiveEventsAndCancelIsSafe(t *testing.T) {
	bus := NewEventBus(8)
	events, cancel := bus.Subscribe(4)

	bus.Publish(KernelEvent{Type: EventObjectCreated, ObjectID: "A"})

	select {
	case received := <-events:
		if received.ObjectID != "A" {
			t.Fatalf("received object %q, want A", received.ObjectID)
		}
	case <-time.After(time.Second):
		t.Fatal("subscriber did not receive the published event")
	}

	cancel()
	// Publishing after cancel must not panic. The bus keeps a snapshot of subscribers while
	// delivering, so a close of the channel here would be a send-on-closed-channel panic.
	bus.Publish(KernelEvent{Type: EventObjectUpdated, ObjectID: "B"})
}

func TestRecentAndSinceUseTheSequenceCursor(t *testing.T) {
	bus := NewEventBus(3)
	for index := 0; index < 5; index++ {
		bus.Publish(KernelEvent{Type: EventObjectCreated, ObjectID: "OBJ"})
	}

	// The ring keeps the newest three events: sequences 3, 4 and 5.
	recent := bus.Recent(10)
	if len(recent) != 3 {
		t.Fatalf("recent retains %d events, want 3", len(recent))
	}
	if recent[0].Seq != 3 || recent[2].Seq != 5 {
		t.Fatalf("recent sequence window = %d..%d, want 3..5", recent[0].Seq, recent[2].Seq)
	}

	since := bus.Since(3)
	if len(since) != 2 || since[0].Seq != 4 || since[1].Seq != 5 {
		t.Fatalf("since(3) returned %d events, want sequences 4 and 5", len(since))
	}

	// A cursor older than the retained window is not an error: the reader gets what exists.
	if got := len(bus.Since(0)); got != 3 {
		t.Fatalf("since(0) returned %d events, want the 3 retained", got)
	}
}

func TestSlowSubscriberDoesNotBlockThePublisher(t *testing.T) {
	bus := NewEventBus(8)
	_, cancel := bus.Subscribe(1)
	defer cancel()

	start := time.Now()
	for index := 0; index < 50; index++ {
		bus.Publish(KernelEvent{Type: EventObjectCreated, ObjectID: "OBJ"})
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("publishing 50 events to a full subscriber took %s; delivery must not block", elapsed)
	}
}

func TestRecentOnEmptyBusIsEmpty(t *testing.T) {
	bus := NewEventBus(0)
	if got := bus.Recent(10); len(got) != 0 {
		t.Fatalf("empty bus returned %d recent events", len(got))
	}
	if got := bus.Len(); got != 0 {
		t.Fatalf("empty bus length = %d", got)
	}
}
