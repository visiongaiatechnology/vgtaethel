// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_dashboard_stream_handlers_test.go
// Purpose: SSE contract — cursor replay, bounded frames, client ceiling and request rejection.
//
// The stream never finishes on its own in production, so every test drives it with a cancellable
// context and asserts that cancellation ends the handler instead of leaking the connection.

package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go-aethel/sphere"
)

// dashboardStreamRecorder is a concurrency-safe ResponseWriter with Flush, so a handler that
// streams while the test reads the body does not race.
type dashboardStreamRecorder struct {
	mu      sync.Mutex
	header  http.Header
	status  int
	body    bytes.Buffer
	flushes int
}

func newDashboardStreamRecorder() *dashboardStreamRecorder {
	return &dashboardStreamRecorder{header: make(http.Header)}
}

func (recorder *dashboardStreamRecorder) Header() http.Header { return recorder.header }

func (recorder *dashboardStreamRecorder) WriteHeader(status int) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if recorder.status == 0 {
		recorder.status = status
	}
}

func (recorder *dashboardStreamRecorder) Write(payload []byte) (int, error) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if recorder.status == 0 {
		recorder.status = http.StatusOK
	}
	return recorder.body.Write(payload)
}

func (recorder *dashboardStreamRecorder) Flush() {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.flushes++
}

func (recorder *dashboardStreamRecorder) bodySnapshot() string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return recorder.body.String()
}

func (recorder *dashboardStreamRecorder) snapshot() (int, http.Header, string, int) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	header := recorder.header.Clone()
	return recorder.status, header, recorder.body.String(), recorder.flushes
}

// runDashboardStream starts the handler on a cancellable request and returns a stop function
// that cancels it and waits for the handler to return.
func runDashboardStream(t *testing.T, target string, headers map[string]string) (*dashboardStreamRecorder, func()) {
	t.Helper()
	recorder := newDashboardStreamRecorder()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	ctx, cancel := context.WithCancel(request.Context())
	done := make(chan struct{})
	go func() {
		HandleSphereDashboardStream(recorder, request.WithContext(ctx))
		close(done)
	}()
	stop := func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("dashboard stream handler did not return after cancellation")
		}
	}
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			cancel()
			<-done
		}
	})
	return recorder, stop
}

func waitForDashboardStream(t *testing.T, recorder *dashboardStreamRecorder, marker string) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		body := recorder.bodySnapshot()
		if strings.Contains(body, marker) {
			return body
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("dashboard stream never emitted %q; body=%q", marker, recorder.bodySnapshot())
	return ""
}

func TestDashboardStreamReplaysFromCursor(t *testing.T) {
	initTestSphereEnv(t)
	service, err := getSphereService()
	if err != nil {
		t.Fatalf("getSphereService: %v", err)
	}
	bus := service.Kernel().Events()
	first := bus.Publish(sphere.KernelEvent{Type: sphere.EventObjectCreated, ObjectID: "OBJ-STREAM-1"})
	bus.Publish(sphere.KernelEvent{Type: sphere.EventObjectUpdated, ObjectID: "OBJ-STREAM-2"})

	recorder, stop := runDashboardStream(t, fmt.Sprintf("/v1/sphere/dashboard/stream?since=%d", first.Seq-1), nil)
	body := waitForDashboardStream(t, recorder, "OBJ-STREAM-2")
	stop()

	status, header, fullBody, flushes := recorder.snapshot()
	if status != http.StatusOK {
		t.Fatalf("stream status = %d, body=%q", status, fullBody)
	}
	if contentType := header.Get("Content-Type"); !strings.Contains(contentType, "text/event-stream") {
		t.Fatalf("stream content type = %q", contentType)
	}
	if cacheControl := header.Get("Cache-Control"); !strings.Contains(cacheControl, "no-cache") {
		t.Fatalf("stream cache control = %q", cacheControl)
	}
	for _, required := range []string{"retry: ", "event: ready", `"latest_seq"`, "event: kernel", "OBJ-STREAM-1", "OBJ-STREAM-2", "id: "} {
		if !strings.Contains(body, required) {
			t.Fatalf("stream body is missing %q: %q", required, body)
		}
	}
	if flushes == 0 {
		t.Fatal("stream never flushed a frame")
	}
}

func TestDashboardStreamUsesLastEventIDHeader(t *testing.T) {
	initTestSphereEnv(t)
	service, err := getSphereService()
	if err != nil {
		t.Fatalf("getSphereService: %v", err)
	}
	bus := service.Kernel().Events()
	first := bus.Publish(sphere.KernelEvent{Type: sphere.EventObjectCreated, ObjectID: "OBJ-HEADER-1"})
	bus.Publish(sphere.KernelEvent{Type: sphere.EventObjectCreated, ObjectID: "OBJ-HEADER-2"})

	recorder, stop := runDashboardStream(t,
		"/v1/sphere/dashboard/stream",
		map[string]string{"Last-Event-ID": fmt.Sprintf("%d", first.Seq)},
	)
	body := waitForDashboardStream(t, recorder, "OBJ-HEADER-2")
	stop()
	if strings.Contains(body, "OBJ-HEADER-1") {
		t.Fatalf("Last-Event-ID replay repeated an already-seen event: %q", body)
	}
}

func TestDashboardStreamRebuildsOversizedEvents(t *testing.T) {
	huge := sphere.KernelEvent{
		Seq:      42,
		Type:     sphere.EventObjectUpdated,
		ObjectID: "OBJ-BIG",
		Payload:  map[string]interface{}{"blob": strings.Repeat("x", 100*1024)},
	}
	payload := marshalDashboardStreamEvent(huge)
	if len(payload) > dashboardStreamMaxEventBytes {
		t.Fatalf("oversized event frame is %d bytes, bound is %d", len(payload), dashboardStreamMaxEventBytes)
	}
	if strings.Contains(string(payload), strings.Repeat("x", 1024)) {
		t.Fatal("oversized event payload leaked into the frame")
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("bounded frame is not JSON: %v", err)
	}

	small := sphere.KernelEvent{Seq: 7, Type: sphere.EventObjectCreated, ObjectID: "OBJ-SMALL"}
	smallPayload := marshalDashboardStreamEvent(small)
	if !strings.Contains(string(smallPayload), `"object_id":"OBJ-SMALL"`) {
		t.Fatalf("small event lost its identity: %s", smallPayload)
	}
}

func TestDashboardStreamRejectsBadRequests(t *testing.T) {
	initTestSphereEnv(t)

	postRecorder := httptest.NewRecorder()
	HandleSphereDashboardStream(postRecorder, httptest.NewRequest(http.MethodPost, "/v1/sphere/dashboard/stream", nil))
	if postRecorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST stream answered %d, want 405", postRecorder.Code)
	}

	badCursorRecorder := httptest.NewRecorder()
	HandleSphereDashboardStream(badCursorRecorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/dashboard/stream?since=abc", nil))
	if badCursorRecorder.Code != http.StatusBadRequest {
		t.Fatalf("bad since answered %d, want 400: %s", badCursorRecorder.Code, badCursorRecorder.Body.String())
	}
	if !strings.Contains(badCursorRecorder.Body.String(), "unsigned integer") {
		t.Fatalf("bad since response is not explanatory: %s", badCursorRecorder.Body.String())
	}
}

func TestDashboardStreamClientCeiling(t *testing.T) {
	initTestSphereEnv(t)

	previousLimit := dashboardMaxSSEClients
	dashboardMaxSSEClients = 1
	t.Cleanup(func() { dashboardMaxSSEClients = previousLimit })

	release, acquired := acquireDashboardSSEClient()
	if !acquired {
		t.Fatal("first stream slot was refused")
	}
	t.Cleanup(release)

	recorder := httptest.NewRecorder()
	HandleSphereDashboardStream(recorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/dashboard/stream", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("second stream answered %d, want 503: %s", recorder.Code, recorder.Body.String())
	}
	release()

	// After the slot is returned a stream is accepted again; it is cancelled immediately, so
	// this proves the ceiling is released rather than a one-way counter.
	streamRecorder, stop := runDashboardStream(t, "/v1/sphere/dashboard/stream", nil)
	waitForDashboardStream(t, streamRecorder, "event: ready")
	stop()
}

func TestDashboardStreamCursorParsing(t *testing.T) {
	cases := []struct {
		name    string
		target  string
		header  string
		want    uint64
		wantErr bool
	}{
		{name: "empty", target: "/v1/sphere/dashboard/stream"},
		{name: "query", target: "/v1/sphere/dashboard/stream?since=42", want: 42},
		{name: "header", target: "/v1/sphere/dashboard/stream", header: "7", want: 7},
		{name: "query wins", target: "/v1/sphere/dashboard/stream?since=42", header: "7", want: 42},
		{name: "bad query", target: "/v1/sphere/dashboard/stream?since=abc", wantErr: true},
		{name: "bad header is ignored", target: "/v1/sphere/dashboard/stream", header: "not-a-number"},
	}
	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, testCase.target, nil)
			if testCase.header != "" {
				request.Header.Set("Last-Event-ID", testCase.header)
			}
			cursor, err := dashboardStreamCursor(request)
			if testCase.wantErr {
				if err == nil {
					t.Fatalf("expected a cursor error, got %d", cursor)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected cursor error: %v", err)
			}
			if cursor != testCase.want {
				t.Fatalf("cursor = %d, want %d", cursor, testCase.want)
			}
		})
	}
}
