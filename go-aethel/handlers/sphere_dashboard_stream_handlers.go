// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_dashboard_stream_handlers.go
// Purpose: Server-sent-events channel for the dashboard (GET /v1/sphere/dashboard/stream).
//
// The dashboard used to poll GET /v1/sphere/events every three seconds. This endpoint streams
// the same kernel event bus, replaying from a cursor so a reconnect does not lose the window,
// and re-sending a bounded heartbeat so a dead connection is detected. It is a bounded
// resource: a hard client ceiling, a per-write deadline, an event-size ceiling and a maximum
// stream age before the client is asked to reconnect, all below the server's 5-minute write
// timeout. The polling endpoint remains and the frontend falls back to it.

package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"go-aethel/sphere"
)

const (
	// dashboardStreamHeartbeat is how often a comment frame is sent on an idle stream. It is
	// shorter than the write deadline so a healthy stream is never killed for being quiet.
	dashboardStreamHeartbeat = 15 * time.Second
	// dashboardStreamMaxAge ends a stream before the server's 5-minute WriteTimeout would.
	// The client reconnects with its cursor, so ending here is a lifecycle step, not a fault.
	dashboardStreamMaxAge = 4 * time.Minute
	// dashboardStreamWriteTimeout bounds one blocked write to a slow reader.
	dashboardStreamWriteTimeout = 30 * time.Second
	// dashboardStreamMaxEventBytes bounds one SSE data frame. Kernel event payloads come from
	// the object store, so a large payload must not become a large frame.
	dashboardStreamMaxEventBytes = 16 << 10
	// dashboardStreamMaxReplay bounds the catch-up burst on connect.
	dashboardStreamMaxReplay = 256
	// dashboardStreamSubscriberBuffer bounds live events held for one client before the bus
	// is allowed to drop them (the 30 s snapshot refresh remains the correctness fallback).
	dashboardStreamSubscriberBuffer = 64
	// dashboardStreamRetryMillis is the browser's base reconnect delay.
	dashboardStreamRetryMillis = 3000
)

// dashboardMaxSSEClients is the process-wide ceiling on concurrent event streams. It is a
// variable so tests can prove the limit; production never changes it.
var dashboardMaxSSEClients = 8

var dashboardSSEClients struct {
	mu     sync.Mutex
	active int
}

// acquireDashboardSSEClient reserves one stream slot. The returned release function is safe to
// call more than once; a denied acquisition returns no release function.
func acquireDashboardSSEClient() (func(), bool) {
	dashboardSSEClients.mu.Lock()
	defer dashboardSSEClients.mu.Unlock()
	if dashboardMaxSSEClients <= 0 || dashboardSSEClients.active >= dashboardMaxSSEClients {
		return nil, false
	}
	dashboardSSEClients.active++
	var once sync.Once
	return func() {
		once.Do(func() {
			dashboardSSEClients.mu.Lock()
			dashboardSSEClients.active--
			dashboardSSEClients.mu.Unlock()
		})
	}, true
}

type dashboardStreamReady struct {
	LatestSeq        uint64 `json:"latest_seq"`
	RetainedEvents   int    `json:"retained_events"`
	SchemaVersion    int    `json:"schema_version"`
	MaxStreamSeconds int    `json:"max_stream_seconds"`
}

type dashboardStreamReconnect struct {
	LatestSeq uint64 `json:"latest_seq"`
	Reason    string `json:"reason"`
}

// HandleSphereDashboardStream answers GET /v1/sphere/dashboard/stream?since=<seq>.
func HandleSphereDashboardStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONStatus(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	flusher, canFlush := w.(http.Flusher)
	if !canFlush {
		writeJSONStatus(w, "stream_unavailable", http.StatusInternalServerError)
		return
	}
	service, sphereErr := getSphereService()
	if sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	since, err := dashboardStreamCursor(r)
	if err != nil {
		writeJSONStatus(w, "since must be an unsigned integer", http.StatusBadRequest)
		return
	}
	release, acquired := acquireDashboardSSEClient()
	if !acquired {
		writeJSONStatus(w, "too many event streams", http.StatusServiceUnavailable)
		return
	}
	defer release()

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	controller := http.NewResponseController(w)
	writeRaw := func(frame string) bool {
		if err := controller.SetWriteDeadline(time.Now().Add(dashboardStreamWriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			log.Printf("[SPHERE] dashboard stream write deadline: %v", err)
			return false
		}
		if _, err := io.WriteString(w, frame); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	writeEvent := func(name string, id uint64, data []byte) bool {
		var builder strings.Builder
		builder.Grow(len(data) + 64)
		if id > 0 {
			fmt.Fprintf(&builder, "id: %d\n", id)
		}
		builder.WriteString("event: ")
		builder.WriteString(name)
		builder.WriteString("\ndata: ")
		builder.Write(data)
		builder.WriteString("\n\n")
		return writeRaw(builder.String())
	}

	bus := service.Kernel().Events()
	// Subscribe before replaying: an event published between the replay read and the first
	// loop iteration would otherwise be lost until the next one triggered a refresh.
	events, unsubscribe := bus.Subscribe(dashboardStreamSubscriberBuffer)
	defer unsubscribe()

	if !writeRaw(fmt.Sprintf("retry: %d\n\n", dashboardStreamRetryMillis)) {
		return
	}
	ready, marshalErr := json.Marshal(dashboardStreamReady{
		LatestSeq:        bus.Latest(),
		RetainedEvents:   bus.Len(),
		SchemaVersion:    sphere.EventSchemaVersion,
		MaxStreamSeconds: int(dashboardStreamMaxAge / time.Second),
	})
	if marshalErr != nil {
		log.Printf("[SPHERE] dashboard stream ready frame: %v", marshalErr)
		return
	}
	if !writeEvent("ready", 0, ready) {
		return
	}

	replay := bus.Since(since)
	if len(replay) > dashboardStreamMaxReplay {
		replay = replay[len(replay)-dashboardStreamMaxReplay:]
	}
	for _, event := range replay {
		if !writeEvent("kernel", event.Seq, marshalDashboardStreamEvent(event)) {
			return
		}
	}

	heartbeat := time.NewTicker(dashboardStreamHeartbeat)
	defer heartbeat.Stop()
	startedAt := time.Now()
	for {
		select {
		case <-r.Context().Done():
			return
		case event := <-events:
			if !writeEvent("kernel", event.Seq, marshalDashboardStreamEvent(event)) {
				return
			}
		case <-heartbeat.C:
			if time.Since(startedAt) >= dashboardStreamMaxAge {
				tail, marshalTailErr := json.Marshal(dashboardStreamReconnect{
					LatestSeq: bus.Latest(),
					Reason:    "max_stream_age",
				})
				if marshalTailErr != nil {
					log.Printf("[SPHERE] dashboard stream reconnect frame: %v", marshalTailErr)
					return
				}
				// The response is already committed; the close itself tells the client to
				// reconnect, so a failed tail write needs no further reporting.
				_ = writeEvent("reconnect", 0, tail)
				return
			}
			if !writeRaw(": keepalive\n\n") {
				return
			}
		}
	}
}

// dashboardStreamCursor reads the resumption cursor. The query names an explicit cursor; the
// Last-Event-ID header is what an EventSource sends on its own reconnect. A malformed header is
// treated as 0 rather than as a fatal request error: the browser owns that value, and a proxy
// that rewrote it must not break the stream. A malformed explicit query is a client error.
func dashboardStreamCursor(r *http.Request) (uint64, error) {
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		return strconv.ParseUint(raw, 10, 64)
	}
	raw := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	if raw == "" {
		return 0, nil
	}
	parsed, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, nil
	}
	return parsed, nil
}

// marshalDashboardStreamEvent serialises one event into a bounded frame payload. The payload
// map is the only unbounded part of a KernelEvent; when the full event exceeds the frame bound
// it is sent without its payload, and a still-oversized envelope is reduced to its identity.
func marshalDashboardStreamEvent(event sphere.KernelEvent) []byte {
	full, err := json.Marshal(event)
	if err == nil && len(full) <= dashboardStreamMaxEventBytes {
		return full
	}
	envelope := event
	envelope.Payload = nil
	trimmed, trimErr := json.Marshal(envelope)
	if trimErr == nil && len(trimmed) <= dashboardStreamMaxEventBytes {
		return trimmed
	}
	minimal := struct {
		Seq            uint64 `json:"seq"`
		Type           string `json:"type"`
		ObjectID       string `json:"object_id,omitempty"`
		PayloadOmitted bool   `json:"payload_omitted"`
	}{
		Seq:            event.Seq,
		Type:           event.Type,
		ObjectID:       event.ObjectID,
		PayloadOmitted: true,
	}
	reduced, reduceErr := json.Marshal(minimal)
	if reduceErr != nil {
		// Fixed scalar fields cannot fail to marshal; the literal keeps the stream valid.
		return []byte(`{"payload_omitted":true}`)
	}
	return reduced
}
