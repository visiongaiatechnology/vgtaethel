// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/events.go
// Purpose: Typed, schema-versioned Sphere event bus (SPH-015 / SPH-016).
//
// A Sphere event names what changed, in which object, at which revision, and by whom.
// Two consumers matter and both need the same record: the server-side plane (kernel health,
// audit, later SSE live updates) and the operator interfaces (dashboard, live flow). A
// free-form map published from four different places would give each of them a different
// shape, so the envelope is a type and every publish goes through it.

package sphere

import (
	"strings"
	"sync"
	"time"
)

// EventSchemaVersion is the shape version of KernelEvent.
//
// It is carried on every event, not only on the type: an event that was written last month
// and is replayed from a log must be readable as what it was, even after the envelope grows
// a field. The version is bumped when a field is removed or its meaning changes, never for
// an additive field.
const EventSchemaVersion = 1

// Event type names. They are constants because a string spelled in two places is a string
// that eventually means two things.
const (
	EventObjectCreated  = "object.created"
	EventObjectUpdated  = "object.updated"
	EventObjectDeleted  = "object.deleted"
	EventObjectRestored = "object.restored"
	EventObjectPurged   = "object.purged"
	EventCommandRun     = "command.executed"
)

// KernelEvent is one immutable fact about the Sphere workspace.
//
// Seq is assigned by the bus and is the cursor a reader uses to resume: clients ask for
// events after the last Seq they saw, which is exactly why a timestamp is not enough
// (two events can share a millisecond, and clock changes must not reorder the stream).
type KernelEvent struct {
	Seq           uint64                 `json:"seq"`
	ID            string                 `json:"id"`
	Type          string                 `json:"type"`
	SchemaVersion int                    `json:"schema_version"`
	Timestamp     time.Time              `json:"timestamp"`
	Actor         string                 `json:"actor,omitempty"`
	SourceApp     string                 `json:"source_app,omitempty"`
	CorrelationID string                 `json:"correlation_id,omitempty"`
	ObjectID      string                 `json:"object_id,omitempty"`
	ObjectType    ObjectType             `json:"object_type,omitempty"`
	Revision      int                    `json:"revision,omitempty"`
	Payload       map[string]interface{} `json:"payload,omitempty"`
}

type eventSubscription struct {
	ch chan KernelEvent
}

// EventBus distributes KernelEvents to live subscribers and keeps a bounded history.
//
// The ring is bounded on purpose: a workspace that runs for weeks must not accumulate every
// event in memory. A reader that falls further behind than the ring either resumes from the
// oldest retained event (cursor too old) or from the exact point it left (cursor retained);
// an unbounded slice would instead grow until the process needed more memory every day.
type EventBus struct {
	mu       sync.RWMutex
	subs     map[int]*eventSubscription
	nextSub  int
	ring     []KernelEvent
	ringSize int
	seq      uint64
}

// NewEventBus returns a bus that retains at most ringSize events. A non-positive size keeps
// the default of 256, so a caller cannot accidentally disable history and break resumption.
func NewEventBus(ringSize int) *EventBus {
	if ringSize <= 0 {
		ringSize = 256
	}
	return &EventBus{
		subs:     make(map[int]*eventSubscription),
		ringSize: ringSize,
	}
}

// Publish stamps and delivers an event. It returns the stamped copy, which is the only
// version a caller may rely on: Seq, ID, Timestamp and SchemaVersion are filled here.
//
// Delivery is non-blocking. A subscriber whose buffer is full loses the event rather than
// stalling the writer that produced it — a slow dashboard must not be able to freeze the
// object store. Losing an event is visible to that subscriber (it can re-read Recent/Since),
// while blocking the store is not visible to anyone.
func (b *EventBus) Publish(event KernelEvent) KernelEvent {
	b.mu.Lock()
	b.seq++
	event.Seq = b.seq
	if strings.TrimSpace(event.ID) == "" {
		event.ID = GenerateID("EVT")
	}
	if event.SchemaVersion == 0 {
		event.SchemaVersion = EventSchemaVersion
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}
	b.ring = append(b.ring, event)
	if len(b.ring) > b.ringSize {
		b.ring = append([]KernelEvent(nil), b.ring[len(b.ring)-b.ringSize:]...)
	}
	subs := make([]*eventSubscription, 0, len(b.subs))
	for _, sub := range b.subs {
		subs = append(subs, sub)
	}
	b.mu.Unlock()

	for _, sub := range subs {
		select {
		case sub.ch <- event:
		default:
			// Deliberately dropped; see the method comment.
		}
	}
	return event
}

// Subscribe returns a channel of live events and a cancel function.
//
// cancel does not close the channel: Publish may already hold a snapshot of subscribers and
// close would turn an ordinary unsubscribe into a send-on-closed-channel panic. After cancel
// the channel simply stops receiving and is collected with the subscription.
func (b *EventBus) Subscribe(buffer int) (<-chan KernelEvent, func()) {
	if buffer <= 0 {
		buffer = 16
	}
	sub := &eventSubscription{ch: make(chan KernelEvent, buffer)}
	b.mu.Lock()
	id := b.nextSub
	b.nextSub++
	b.subs[id] = sub
	b.mu.Unlock()

	cancel := func() {
		b.mu.Lock()
		delete(b.subs, id)
		b.mu.Unlock()
	}
	return sub.ch, cancel
}

// Recent returns up to limit events, oldest first. It is the replay path for a reader that
// connects after the fact, and the diagnostics payload for kernel health.
func (b *EventBus) Recent(limit int) []KernelEvent {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if limit <= 0 || limit > len(b.ring) {
		limit = len(b.ring)
	}
	start := len(b.ring) - limit
	result := make([]KernelEvent, limit)
	copy(result, b.ring[start:])
	return result
}

// Since returns every retained event with Seq greater than cursor, oldest first.
//
// An unknown cursor (0, or older than the retained window) is not an error: the reader gets
// what is still there and learns from Latest() where the window now starts. Refusing would
// force every reconnecting client to special-case a restart it cannot distinguish from a
// slow one.
func (b *EventBus) Since(cursor uint64) []KernelEvent {
	b.mu.RLock()
	defer b.mu.RUnlock()
	result := make([]KernelEvent, 0, len(b.ring))
	for _, event := range b.ring {
		if event.Seq > cursor {
			result = append(result, event)
		}
	}
	return result
}

// Latest returns the most recent sequence number, or 0 when nothing was published yet.
func (b *EventBus) Latest() uint64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.seq
}

// Len returns the number of retained events.
func (b *EventBus) Len() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.ring)
}
