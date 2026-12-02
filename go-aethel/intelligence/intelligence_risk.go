package intelligence

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"go-aethel/security"
)

type RegionalRiskData struct {
	RegionID           string   `json:"region_id"`
	RegionName         string   `json:"region_name"`
	OverallRisk        float64  `json:"overall_risk"`
	GeopoliticalRisk   float64  `json:"geopolitical_risk"`
	ConflictRisk       float64  `json:"conflict_risk"`
	CyberRisk          float64  `json:"cyber_risk"`
	InfrastructureRisk float64  `json:"infrastructure_risk"`
	EconomicRisk       float64  `json:"economic_risk"`
	PrimaryDrivers     []string `json:"primary_drivers"`
	Trend              string   `json:"trend"`
	// AI evaluation metadata for Global Watch HUD
	EvaluationSource string    `json:"evaluation_source,omitempty"`
	AINarrative      string    `json:"ai_narrative,omitempty"`
	AIModelID        string    `json:"ai_model_id,omitempty"`
	AIEvaluatedAt    time.Time `json:"ai_evaluated_at,omitempty"`
	NextRefreshAt    time.Time `json:"next_refresh_at,omitempty"`
	CacheAgeHours    float64   `json:"cache_age_hours,omitempty"`
	// References: event titles / source URLs for the region detail popup (never invented).
	References []RiskReference `json:"references,omitempty"`
}

func (s *IntelligenceStore) ComputeAllRegionalRisks() []RegionalRiskData {
	d := s.Snapshot()
	regions := RegionalRiskCatalog()
	out := make([]RegionalRiskData, 0, len(regions))
	now := time.Now().UTC()
	refsByRegion := map[string][]RiskReference{}

	for _, r := range regions {
		var geopot, conflict, cyber, infra, eco float64
		drivers := []string{}

		for _, ev := range d.Events {
			if !PointInCatalogBBox(r, ev.Latitude, ev.Longitude) {
				continue
			}
			// Collect reference (title + real SourceURL only)
			if title := strings.TrimSpace(ev.Title); title != "" {
				ref := RiskReference{Title: TruncateIntel(title, 160), Source: strings.TrimSpace(ev.Source)}
				if u := strings.TrimSpace(ev.SourceURL); u != "" {
					ref.URL = TruncateIntel(u, 1024)
				}
				if len(refsByRegion[r.ID]) < 12 {
					refsByRegion[r.ID] = append(refsByRegion[r.ID], ref)
				}
			}
			dt := now.Sub(ev.ObservedAt).Hours()
			if dt < 0 {
				dt = 0
			}
			freshness := 1.0 / (1.0 + 0.02*dt)

			sevMult := 1.0
			if ev.Severity == "medium" {
				sevMult = 1.5
			} else if ev.Severity == "high" {
				sevMult = 2.5
			}

			confMult := float64(ev.Confidence) / 100.0

			weight := 10.0
			domain := strings.ToLower(ev.Summary)

			if strings.Contains(domain, "cyber") || ev.ID == "watch_cyber" {
				weight = 12.0
				cyber += weight * sevMult * freshness * confMult
				if ev.Severity == "high" && freshness > 0.5 {
					drivers = append(drivers, "Cyber: "+ev.Title)
				}
			} else if strings.Contains(domain, "eco") || strings.Contains(domain, "econ") {
				weight = 8.0
				eco += weight * sevMult * freshness * confMult
				if ev.Severity == "high" && freshness > 0.5 {
					drivers = append(drivers, "Economic: "+ev.Title)
				}
			} else if strings.Contains(domain, "conflict") || strings.Contains(domain, "hum") {
				weight = 15.0
				conflict += weight * sevMult * freshness * confMult
				if ev.Severity == "high" && freshness > 0.5 {
					drivers = append(drivers, "Conflict: "+ev.Title)
				}
			} else if strings.Contains(domain, "geo") {
				weight = 10.0
				geopot += weight * sevMult * freshness * confMult
				if ev.Severity == "high" && freshness > 0.5 {
					drivers = append(drivers, "Geopolitical: "+ev.Title)
				}
			} else {
				weight = 10.0
				infra += weight * sevMult * freshness * confMult
				if ev.Severity == "high" && freshness > 0.5 {
					drivers = append(drivers, "Infrastructure: "+ev.Title)
				}
			}
		}

		if geopot > 100 {
			geopot = 100
		}
		if conflict > 100 {
			conflict = 100
		}
		if cyber > 100 {
			cyber = 100
		}
		if infra > 100 {
			infra = 100
		}
		if eco > 100 {
			eco = 100
		}

		maxRisk := geopot
		if conflict > maxRisk {
			maxRisk = conflict
		}
		if cyber > maxRisk {
			maxRisk = cyber
		}
		if infra > maxRisk {
			maxRisk = infra
		}
		if eco > maxRisk {
			maxRisk = eco
		}

		avgRisk := (geopot + conflict + cyber + infra + eco) / 5.0
		overall := 0.6*maxRisk + 0.4*avgRisk
		if overall > 100 {
			overall = 100
		}

		trend := "stable"
		if overall > 50 {
			trend = "up"
		} else if overall < 15 {
			trend = "down"
		}

		out = append(out, RegionalRiskData{
			RegionID:           r.ID,
			RegionName:         r.Name,
			OverallRisk:        overall,
			GeopoliticalRisk:   geopot,
			ConflictRisk:       conflict,
			CyberRisk:          cyber,
			InfrastructureRisk: infra,
			EconomicRisk:       eco,
			PrimaryDrivers:     drivers,
			Trend:              trend,
			EvaluationSource:   "deterministic",
			References:         refsByRegion[r.ID],
		})
	}
	return out
}

func (s *IntelligenceStore) GenerateNeuralCoreEvaluation() (string, error) {
	d := s.Snapshot()
	risks := s.ComputeAllRegionalRisks()

	var risksText strings.Builder
	for _, r := range risks {
		risksText.WriteString(fmt.Sprintf("- %s: Overall Risk %.1f%% (Trend: %s, Cyber: %.1f%%, Conflict: %.1f%%, Geopolitical: %.1f%%)\n", r.RegionName, r.OverallRisk, r.Trend, r.CyberRisk, r.ConflictRisk, r.GeopoliticalRisk))
	}

	var eventsText strings.Builder
	limit := 10
	if len(d.Events) < limit {
		limit = len(d.Events)
	}
	for i := 0; i < limit; i++ {
		ev := d.Events[len(d.Events)-1-i]
		eventsText.WriteString(fmt.Sprintf("- [%s] %s: %s\n", ev.Severity, ev.Title, ev.Summary))
	}

	systemPrompt := "You are VGT AETHEL, a sovereign local Personal Intelligence Operating System. Evaluate the current world state and local state situation."
	userPrompt := fmt.Sprintf(`Aktuelle Risikomatrix:
%s

Neueste Beobachtungen:
%s

Bitte erstelle eine prägnante, professionelle Lagebewertung im JSON-Format mit genau zwei Feldern:
1. "world_state": Eine geopolitische und cyber-sicherheitsbezogene Einschätzung der globalen Lage (max. 150 Wörter).
2. "local_state": Eine Bewertung, wie diese globalen Lagen Deutschland und die direkte Umgebung des Operators (Wirtschaft, Störungen, Cyber) beeinflussen (max. 150 Wörter).

Antworte ausschließlich im folgenden validen JSON-Format ohne Markdown-Wrapper:
{
  "world_state": "Globale Lagebeschreibung...",
  "local_state": "Lokale Auswirkungen..."
}`, risksText.String(), eventsText.String())

	if s.ChatEvaluator == nil {
		return "", errors.New("ChatEvaluator is not registered")
	}
	return s.ChatEvaluator(systemPrompt, userPrompt)
}

func (s *IntelligenceStore) UpdateEvaluation() (NeuralCoreEvaluation, error) {
	raw, err := s.GenerateNeuralCoreEvaluation()
	if err != nil {
		return NeuralCoreEvaluation{}, err
	}

	var parsed struct {
		WorldState string `json:"world_state"`
		LocalState string `json:"local_state"`
	}

	cleaned := raw
	if strings.HasPrefix(cleaned, "```json") {
		cleaned = strings.TrimPrefix(cleaned, "```json")
		cleaned = strings.TrimSuffix(cleaned, "```")
	} else if strings.HasPrefix(cleaned, "```") {
		cleaned = strings.TrimPrefix(cleaned, "```")
		cleaned = strings.TrimSuffix(cleaned, "```")
	}
	cleaned = strings.TrimSpace(cleaned)

	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil {
		parsed.WorldState = raw
		parsed.LocalState = "Lokale Implikationen konnten aufgrund eines Formatierungsfehlers nicht separat extrahiert werden."
	}

	evaluation := NeuralCoreEvaluation{
		WorldState:  parsed.WorldState,
		LocalState:  parsed.LocalState,
		LastUpdated: time.Now().UTC(),
	}
	if s.canonical != nil {
		if err := s.canonical.SetEvaluation(evaluation); err != nil {
			return NeuralCoreEvaluation{}, err
		}
	} else {
		s.mu.Lock()
		s.data.Evaluation = evaluation
		_ = s.saveLocked()
		s.mu.Unlock()
	}

	revision := s.Snapshot().Revision
	s.bus.Publish(IntelligenceBusEvent{
		Type:      "evaluation.updated",
		SubjectID: "core",
		Revision:  revision,
		At:        time.Now().UTC(),
	})
	return evaluation, nil
}

func (s *IntelligenceStore) StartBackgroundEvaluationWorker() {
	go security.ProtectBackgroundWorker("intelligence.evaluation_worker", func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			security.ProtectBackgroundTask("intelligence.hourly_evaluation", func() {
				log.Println("[Intelligence] Automatic hourly situation evaluation triggered...")
				_, _ = s.UpdateEvaluation()
			})
		}
	})
}

func (s *IntelligenceStore) Bus() *IntelligenceBus {
	return s.bus
}
