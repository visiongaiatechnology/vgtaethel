// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_kernel_handlers.go
// Purpose: HTTP control plane for the Sphere kernel — health, app manifests, commands and the
// event stream cursor (SPH-013, SPH-014, SPH-015, SPH-016, SPH-020 backend half).

package handlers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"go-aethel/sphere"
)

// maxCommandBodyBytes bounds a command request. The largest legitimate parameter set is a
// document body, and 512 KiB is far above it while still refusing a body that would be read
// into memory because a client sent a file by mistake.
const maxCommandBodyBytes = 512 * 1024

// HandleSphereKernel answers GET /v1/sphere/kernel with the measured kernel state.
func HandleSphereKernel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	service, sphereErr := getSphereService()
	if sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}

	health := service.Kernel().Health()
	status := http.StatusOK
	if health.Status != "ok" {
		status = http.StatusServiceUnavailable
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(health)
}

// HandleSphereCommands answers GET (list) and POST (dispatch) on /v1/sphere/commands.
func HandleSphereCommands(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	service, sphereErr := getSphereService()
	if sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	router := service.Kernel().Commands()

	switch r.Method {
	case http.MethodGet:
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"commands": router.List(),
			"count":    router.Len(),
		})

	case http.MethodPost:
		// The body is untrusted client input even on a local surface: bound it before
		// decoding so a malformed request cannot become an allocation.
		limited := http.MaxBytesReader(w, r.Body, maxCommandBodyBytes)
		var request sphere.CommandRequest
		if err := json.NewDecoder(limited).Decode(&request); err != nil {
			http.Error(w, `{"error":"invalid_command_json"}`, http.StatusBadRequest)
			return
		}

		result, err := router.Dispatch(r.Context(), request)
		if err != nil {
			writeCommandError(w, err)
			return
		}
		service.Kernel().PublishCommandEvent(result, operatorActor(request.Actor), request.CorrelationID)
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":  "ok",
			"command": result,
		})

	default:
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
	}
}

// writeCommandError maps the router's typed errors onto HTTP status codes.
//
// The three cases are genuinely different for the caller: an unknown command means the UI is
// out of date, a missing parameter means the request is incomplete, and a failed command means
// the backend refused. Flattening them into one 500 would leave the palette unable to say
// which one it was.
func writeCommandError(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	switch {
	case errors.Is(err, sphere.ErrUnknownCommand):
		log.Printf("[SPHERE] command rejected: %v", err)
		w.WriteHeader(http.StatusNotFound)
	case errors.Is(err, sphere.ErrCommandParameter):
		w.WriteHeader(http.StatusBadRequest)
	case errors.Is(err, sphere.ErrCommandFailed):
		log.Printf("[SPHERE] command failed: %v", err)
		w.WriteHeader(http.StatusUnprocessableEntity)
	default:
		log.Printf("[SPHERE] command dispatch error: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
	}
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":   "command_error",
		"message": err.Error(),
	})
}

// HandleSphereEvents answers GET /v1/sphere/events?since=<seq>&limit=<n>.
//
// This is the catch-up read, not the live push. A reader keeps the highest Seq it saw and asks
// for everything after it; the ring keeps a bounded history, so a long pause yields the retained
// window and the response names the latest sequence so the reader can tell it missed events.
func HandleSphereEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	service, sphereErr := getSphereService()
	if sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}

	var since uint64
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			http.Error(w, `{"error":"since must be an unsigned integer"}`, http.StatusBadRequest)
			return
		}
		since = parsed
	}

	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			http.Error(w, `{"error":"limit must be a positive integer"}`, http.StatusBadRequest)
			return
		}
		if parsed > 200 {
			parsed = 200
		}
		limit = parsed
	}

	bus := service.Kernel().Events()
	events := bus.Since(since)
	if len(events) > limit {
		// Hand out the oldest events first, so a reader advances its cursor instead of
		// repeatedly fetching a tail it already processed.
		events = events[:limit]
	}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"events":          events,
		"count":           len(events),
		"latest_seq":      bus.Latest(),
		"retained_events": bus.Len(),
	})
}
