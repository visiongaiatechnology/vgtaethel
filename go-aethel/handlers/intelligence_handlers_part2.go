package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go-aethel/intelligence"
)

func serveIntelligenceStream(w http.ResponseWriter, r *http.Request) {
	if state.intel.Bus() == nil {
		intelligence.WriteIntelJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "event bus starting"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		intelligence.WriteIntelJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unavailable"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	id, events := state.intel.Bus().Subscribe()
	defer state.intel.Bus().Unsubscribe(id)
	fmt.Fprint(w, "event: ready\ndata: {\"type\":\"ready\"}\n\n")
	flusher.Flush()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case event := <-events:
			raw, err := state.intel.Bus().Encode(event)
			if err == nil {
				fmt.Fprintf(w, "event: intelligence\ndata: %s\n\n", raw)
				flusher.Flush()
			}
		case <-heartbeat.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func handleIntelligenceEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if intelligence.SharedIntelStore != nil {
			// Use shared sub model exclusively for unified data (Observation/Event from Ingest)
			subSnap := intelligence.SharedIntelStore.GetSnapshot()
			intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"events": subSnap.Events, "revision": 0})
			return
		}
		d := state.intel.Snapshot()
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"events": d.Events, "revision": d.Revision})
		return
	}
	if r.Method == http.MethodPost {
		var e intelligence.IntelligenceEvent
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&e) != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": "invalid event payload"})
			return
		}
		// U1: intelligence.SharedIntelStore is authoritative; root keeps bridge for cases/SSE.
		if intelligence.SharedIntelStore != nil {
			obsID := e.ID
			if obsID == "" {
				obsID = fmt.Sprintf("obs-http-%d", time.Now().UnixNano())
			}
			raw := strings.TrimSpace(e.Title + " " + e.Summary)
			src := strings.TrimSpace(e.Source)
			if src == "" {
				src = "http-post"
			}
			intelligence.SharedIntelStore.IngestObservation(intelligence.Observation{
				ID: obsID, SourceID: src, RawText: raw, ObservedAt: time.Now().UTC(),
				Latitude: e.Latitude, Longitude: e.Longitude, Domain: "geo",
			})
			e.ID = obsID
			_ = state.intel.ProposeEvent(e)
			intelligence.WriteIntelJSON(w, 201, e)
			return
		}
		if err := state.intel.ProposeEvent(e); err != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, 201, e)
		return
	}
}

func handleIntelligenceCases(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		d := state.intel.Snapshot()
		// Root remains UI authority for full case graph; shared shells for id alignment.
		sharedCases := []any{}
		if intelligence.SharedIntelStore != nil {
			for _, c := range intelligence.SharedIntelStore.ListCases() {
				sharedCases = append(sharedCases, map[string]any{
					"id": c.ID, "title": c.Title, "purpose": c.Purpose,
					"evidence_count": len(c.Evidence), "entity_count": len(c.Entities), "relation_count": len(c.Relations),
				})
			}
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{
			"cases": d.Cases, "revision": d.Revision,
			"shared_cases": sharedCases, "case_id_alignment": "root_create_mirrors_shared_same_id",
		})
		return
	}
	if r.Method == http.MethodPost {
		var req struct {
			Title   string `json:"title"`
			Purpose string `json:"purpose"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req) != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": "invalid case payload"})
			return
		}
		// CreateCase mirrors Shared with the SAME case id (U5 alignment)
		c, err := state.intel.CreateCase(req.Title, req.Purpose)
		if err != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, 201, c)
		return
	}
}

func handleIntelligenceReID(w http.ResponseWriter, r *http.Request) {
	// POST body: { "action": "request"|"approve", "purpose": "...", "request_id": "...", "approver": "..." }
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 5 {
		intelligence.WriteIntelJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	caseID := parts[3]
	var req struct {
		Action    string `json:"action"`
		Purpose   string `json:"purpose"`
		RequestID string `json:"request_id"`
		Approver  string `json:"approver"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req) != nil {
		intelligence.WriteIntelJSON(w, 400, map[string]string{"error": "invalid reid payload"})
		return
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "request", "":
		rr, err := state.intel.RequestReID(caseID, req.Purpose, req.Approver)
		if err != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, 201, rr)
		return
	case "approve":
		rr, err := state.intel.ApproveReID(caseID, req.RequestID, req.Approver)
		if err != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, rr)
		return
	default:
		intelligence.WriteIntelJSON(w, 400, map[string]string{"error": "action must be request or approve"})
		return
	}
}
