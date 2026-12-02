package intelligence

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *IntelligenceStore) Briefing() string {
	d := s.Snapshot()
	alerts := s.Alerts()
	var b strings.Builder
	b.WriteString("# AETHEL GLOBAL WATCH BRIEFING\n\n")
	b.WriteString("Generated: " + time.Now().UTC().Format(time.RFC3339) + "\n\n")
	b.WriteString("## Situation\n")
	b.WriteString(strconv.Itoa(len(d.Events)) + " observations, " + strconv.Itoa(len(alerts)) + " threshold alerts, " + strconv.Itoa(len(d.Cases)) + " active cases.\n\n")
	b.WriteString("## Priority alerts\n")
	if len(alerts) == 0 {
		b.WriteString("- No observation currently meets the configured confidence/severity threshold.\n")
	} else {
		for _, a := range alerts {
			b.WriteString("- [" + a.EventID + "] " + a.Title + " (" + a.Severity + ", " + strconv.Itoa(a.Confidence) + "%)\n")
		}
	}
	b.WriteString("\n## Cross-stream correlations\n")
	correlations := s.Correlations()
	if len(correlations) == 0 {
		b.WriteString("- No evidence-grade correlation inferred.\n")
	} else {
		for _, c := range correlations {
			b.WriteString("- " + c.Label + " (strength " + strconv.Itoa(c.Strength) + "%, observations: " + strings.Join(c.EventIDs, ",") + ")\n")
		}
	}
	b.WriteString("\nAll observations remain proposals until a human opens and validates a case.\n")
	return b.String()
}

// SyncOSINTEvents folds the independent Global Watch collector cache into the
// governed Intelligence Core. It never writes to personal memory: raw public
// observations stay transient/proposed until an operator creates a case.
func (s *IntelligenceStore) SyncOSINTEvents(events []OSINTEvent) int {
	created := 0
	for _, event := range events {
		confidence := int(event.Confidence * 100)
		if confidence < 1 {
			confidence = 50
		}
		severity := "low"
		if event.Status == "alert" && confidence >= 85 {
			severity = "high"
		} else if event.Status == "alert" || event.Domain == DomainCyber {
			severity = "medium"
		}
		intelEvent := IntelligenceEvent{ID: "watch_" + strings.TrimSpace(event.ID), Title: event.Title, Summary: "[" + string(event.Domain) + "] " + event.Summary, Source: event.Source, SourceURL: event.SourceURL, Latitude: event.Lat, Longitude: event.Lon, Confidence: confidence, Severity: severity, ObservedAt: event.Timestamp}
		if strings.TrimSpace(intelEvent.ID) == "watch_" {
			intelEvent.ID = ""
		}
		if err := s.ProposeEvent(intelEvent); err == nil {
			created++
		}
	}
	return created
}

func (s *IntelligenceStore) CaseReport(caseID string) (string, error) {
	d := s.Snapshot()
	for _, c := range d.Cases {
		if c.ID != caseID {
			continue
		}
		var b strings.Builder
		b.WriteString("# " + c.Title + "\n\n")
		b.WriteString("**Purpose:** " + c.Purpose + "\n\n")
		b.WriteString("**Classification:** " + c.Classification + "\n\n## Evidence\n")
		for _, e := range c.Evidence {
			b.WriteString("- [" + e.ID + "] " + e.Source + " · " + e.ValidationStatus + " · SHA-256 `" + e.SHA256 + "`\n")
		}
		b.WriteString("\n## Entities\n")
		for _, e := range c.Entities {
			b.WriteString("- " + e.Label + " (" + e.Kind + ", " + strconv.Itoa(e.Confidence) + "%)\n")
		}
		b.WriteString("\n## Relationships\n")
		for _, r := range c.Relations {
			b.WriteString("- " + r.From + " — " + r.Type + " → " + r.To + " [evidence: " + r.EvidenceID + "]\n")
		}
		return b.String(), nil
	}
	return "", errors.New("case not found")
}

func WriteIntelJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
