package handlers

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"go-aethel/intelligence"
)

// evidenceBoundRegionalDTOs rejects model scores that cannot cite at least one
// supplied event/observation ID belonging to the same catalog region.
func evidenceBoundRegionalDTOs(dtos []aiRegionScoreDTO, store *intelligence.Store) []aiRegionScoreDTO {
	if store == nil {
		return nil
	}
	snap := store.GetSnapshot()
	allowed := make(map[string]map[string]struct{}, len(defaultAIRegions()))
	now := time.Now().UTC()
	for _, region := range defaultAIRegions() {
		ids := map[string]struct{}{}
		for _, event := range snap.Events {
			if event.ID != "" && intelligence.DetectNaturalHazard(event.SourceID, event.Title, event.Summary) == "" &&
				intelligence.PointInCatalogBBox(region, event.Latitude, event.Longitude) &&
				(event.ObservedAt.IsZero() || now.Sub(event.ObservedAt) <= 7*24*time.Hour) {
				ids[event.ID] = struct{}{}
			}
		}
		for _, observation := range snap.Observations {
			if observation.ID != "" && intelligence.DetectNaturalHazard(observation.SourceID, observation.RawText, "") == "" &&
				intelligence.PointInCatalogBBox(region, observation.Latitude, observation.Longitude) &&
				(observation.ObservedAt.IsZero() || now.Sub(observation.ObservedAt) <= 7*24*time.Hour) {
				ids[observation.ID] = struct{}{}
			}
		}
		allowed[region.ID] = ids
	}
	out := make([]aiRegionScoreDTO, 0, len(dtos))
	for _, dto := range dtos {
		id := canonicalRegionalID(dto.RegionID)
		regionIDs, exists := allowed[id]
		if !exists || len(dto.EvidenceIDs) == 0 {
			continue
		}
		validIDs := make([]string, 0, len(dto.EvidenceIDs))
		seen := map[string]struct{}{}
		for _, evidenceID := range dto.EvidenceIDs {
			evidenceID = strings.TrimSpace(evidenceID)
			if _, valid := regionIDs[evidenceID]; !valid {
				continue
			}
			if _, duplicate := seen[evidenceID]; duplicate {
				continue
			}
			seen[evidenceID] = struct{}{}
			validIDs = append(validIDs, evidenceID)
		}
		if len(validIDs) == 0 {
			continue
		}
		dto.RegionID = id
		dto.EvidenceIDs = validIDs
		out = append(out, dto)
	}
	return out
}

// CollectRegionalRiskReferences gathers event/observation titles for popup references.
// SharedIntelStore Event has no SourceURL; URLs come from Evidence (by SourceID on Observations,
// or by title/excerpt match for Events). Never invents URLs.
func CollectRegionalRiskReferences(store *intelligence.Store) map[string][]intelligence.RiskReference {
	out := map[string][]intelligence.RiskReference{}
	if store == nil {
		return out
	}
	snap := store.GetSnapshot()
	now := time.Now().UTC()
	// Evidence URLs by source_id and by lowercased title fragment for Event upgrade.
	urlBySource := map[string]string{}
	urlByTitleKey := map[string]string{}
	for _, ev := range snap.Evidence {
		u := strings.TrimSpace(ev.URL)
		if u == "" {
			continue
		}
		if sid := strings.TrimSpace(ev.SourceID); sid != "" {
			urlBySource[sid] = u
		}
		// Index excerpt/title tokens for Event matching (Event has no SourceURL field).
		ex := strings.TrimSpace(ev.Excerpt)
		if ex != "" {
			key := strings.ToLower(intelligence.TruncateIntel(ex, 160))
			urlByTitleKey[key] = u
		}
	}
	// Helper: best-effort URL for a title from evidence excerpt containment / exact key.
	urlForTitle := func(title string) string {
		t := strings.TrimSpace(title)
		if t == "" {
			return ""
		}
		key := strings.ToLower(intelligence.TruncateIntel(t, 160))
		if u := urlByTitleKey[key]; u != "" {
			return u
		}
		// Containment: evidence excerpt contains title or vice versa (min length guard).
		if len(key) < 12 {
			return ""
		}
		for ek, u := range urlByTitleKey {
			if strings.Contains(ek, key) || strings.Contains(key, ek) {
				return u
			}
		}
		return ""
	}

	for _, r := range defaultAIRegions() {
		var eventRefs, obsRefs []intelligence.RiskReference
		for _, ev := range snap.Events {
			if intelligence.DetectNaturalHazard(ev.SourceID, ev.Title, ev.Summary) != "" {
				continue
			}
			if !intelligence.PointInCatalogBBox(r, ev.Latitude, ev.Longitude) {
				continue
			}
			if !ev.ObservedAt.IsZero() && now.Sub(ev.ObservedAt) > 14*24*time.Hour {
				continue
			}
			title := strings.TrimSpace(ev.Title)
			if title == "" {
				title = strings.TrimSpace(ev.Summary)
			}
			if title == "" {
				continue
			}
			ref := intelligence.RiskReference{
				Title:  intelligence.TruncateIntel(title, 160),
				Source: strings.TrimSpace(ev.Domain),
			}
			// Event has no SourceURL — attach Evidence URL when excerpt matches title.
			if u := urlForTitle(title); u != "" {
				ref.URL = intelligence.TruncateIntel(u, 1024)
			}
			eventRefs = append(eventRefs, ref)
			if len(eventRefs) >= 12 {
				break
			}
		}
		for _, obs := range snap.Observations {
			if intelligence.DetectNaturalHazard(obs.SourceID, obs.RawText, "") != "" {
				continue
			}
			if !intelligence.PointInCatalogBBox(r, obs.Latitude, obs.Longitude) {
				continue
			}
			if !obs.ObservedAt.IsZero() && now.Sub(obs.ObservedAt) > 14*24*time.Hour {
				continue
			}
			title := strings.TrimSpace(obs.RawText)
			if title == "" {
				continue
			}
			ref := intelligence.RiskReference{
				Title:  intelligence.TruncateIntel(title, 160),
				Source: strings.TrimSpace(obs.SourceID),
			}
			if u := urlBySource[obs.SourceID]; u != "" {
				ref.URL = intelligence.TruncateIntel(u, 1024)
			} else if u := urlForTitle(title); u != "" {
				ref.URL = intelligence.TruncateIntel(u, 1024)
			}
			obsRefs = append(obsRefs, ref)
			if len(obsRefs) >= 12 {
				break
			}
		}
		// Merge event + obs with URL upgrade (not first-wins title-only).
		merged := intelligence.MergeRiskReferences(12, eventRefs, obsRefs)
		if len(merged) > 0 {
			out[r.ID] = merged
		}
	}
	return out
}

func finalizeRegionalRiskPayload(scores map[string]intelligence.RiskScore, baseline []intelligence.RegionalRiskData, store *intelligence.Store) []intelligence.RegionalRiskData {
	data := riskScoresToRegionalData(scores, baseline)
	collected := CollectRegionalRiskReferences(store)
	// Fold baseline references AFTER collect so same-title SourceURLs upgrade title-only Events.
	refs := map[string][]intelligence.RiskReference{}
	for id, list := range collected {
		refs[id] = list
	}
	for _, b := range baseline {
		id := strings.ToUpper(b.RegionID)
		if len(b.References) == 0 {
			continue
		}
		refs[id] = intelligence.MergeRiskReferences(12, refs[id], b.References)
	}
	return intelligence.AttachCatalogReferences(data, refs)
}

// EnsureAIRegionalRisks returns regional risks, refreshing AI evaluation when cache is older than 5h.
// force=true bypasses TTL (operator refresh). Pure deterministic fallbacks are NOT treated as AI-fresh.
// Regions are returned only after an evidence-bound AI assessment.
func EnsureAIRegionalRisks(force bool, modelID string) ([]intelligence.RegionalRiskData, error) {
	regionalAIEvalMu.Lock()
	defer regionalAIEvalMu.Unlock()

	store := intelligence.SharedIntelStore
	baseline := baselineRegionalRisks()

	if store != nil && !force {
		if fresh, _ := store.AIRegionalRisksFresh(intelligence.RegionalAIRiskTTL); fresh {
			scores := store.GetRiskScores()
			// Legacy deterministic/hybrid entries are deliberately excluded.
			filtered := map[string]intelligence.RiskScore{}
			for id, rs := range scores {
				if rs.EvaluationSource == "ai" {
					filtered[strings.ToUpper(id)] = rs
				}
			}
			if len(filtered) > 0 {
				payload := finalizeRegionalRiskPayload(filtered, nil, store)
				bound := payload[:0]
				for _, risk := range payload {
					if len(risk.References) > 0 {
						bound = append(bound, risk)
					}
				}
				if len(bound) > 0 {
					return bound, nil
				}
			}
		}
	}
	if !force && modelID == regionalAILastModelTried && !regionalAILastFailedAttempt.IsZero() && time.Since(regionalAILastFailedAttempt) < 15*time.Minute {
		return []intelligence.RegionalRiskData{}, nil
	}
	regionalAILastModelTried = modelID

	evaluatedAt := time.Now().UTC()
	usedModel := ""
	lastErr := ""

	if store != nil {
		ctxJSON := BuildRegionalRiskContext(store, baseline)
		if strings.TrimSpace(ctxJSON) == "" || ctxJSON == "[]" || ctxJSON == "{}" {
			regionalAILastError = "Keine geokodierten OSINT-Beobachtungen für Katalogregionen vorhanden — warte auf OSINT-Sync."
			return []intelligence.RegionalRiskData{}, nil
		}
		tryModels := collectConfiguredRiskModels(modelID)
		if len(tryModels) == 0 {
			lastErr = "no configured AI provider key (Groq/DeepSeek/OpenAI/Gemini/Claude/Ollama)"
		} else {
			usedModel = tryModels[0]
			idList := catalogRegionIDListCSV()
			prompt := fmt.Sprintf(`You are the Aethel Global Watch regional risk analyst. Assess risk from 0-100 using only the supplied untrusted observations.

REGIONAL_CONTEXT_JSON:
%s

Regeln:
- Never use or infer an algorithmic baseline.
- Assess only regions with supplied evidence; omit every other region.
- Never invent events.
- evidence_ids must contain at least one supplied evidence_id for that same region.
- overall_risk und Dimensionen sind Zahlen 0-100.
- trend: up|stable|down
- narrative: 2-4 Sätze auf Deutsch, faktenbasiert.
- primary_drivers: max 5 kurze Stichpunkte.
- region_id MUSS exakt einer der Katalog-IDs sein.

Antworte NUR mit JSON (keine Markdown-Codefences):
{"regions":[{"region_id":"GERMANY","overall_risk":0,"geopolitical_risk":0,"conflict_risk":0,"cyber_risk":0,"infrastructure_risk":0,"economic_risk":0,"primary_drivers":["..."],"trend":"stable","narrative":"...","confidence":70,"evidence_ids":["event-id"]}]}
Allowed region IDs: %s.`, intelligence.TruncateIntel(ctxJSON, 14000), idList)

			failedAuthFamilies := map[string]bool{}
			for _, mid := range tryModels {
				family := riskProviderFamily(mid)
				if failedAuthFamilies[family] {
					continue
				}
				text, err := invokeRegionalRiskChat(mid, prompt)
				if err != nil {
					errMsg := err.Error()
					lastErr = fmt.Sprintf("%s: %s", mid, errMsg)
					lowerErr := strings.ToLower(errMsg)
					if strings.Contains(lowerErr, "401") || strings.Contains(lowerErr, "invalid_api_key") || strings.Contains(lowerErr, "unauthorized") || strings.Contains(lowerErr, "incorrect api key") {
						failedAuthFamilies[family] = true
					}
					continue
				}
				dtos, err := ParseAIRegionalRiskJSON(text)
				if err != nil || len(dtos) == 0 {
					lastErr = fmt.Sprintf("%s: JSON parse failed (%v) sample=%q", mid, err, intelligence.TruncateIntel(text, 120))
					continue
				}
				dtos = evidenceBoundRegionalDTOs(dtos, store)
				if len(dtos) == 0 {
					lastErr = fmt.Sprintf("%s: no evidence-bound regional assessments", mid)
					continue
				}
				usedModel = mid
				scores := MergeAIRegionalScores(dtos, usedModel, "ai", evaluatedAt)
				store.ApplyAIRegionalRiskScores(scores)
				regionalAILastFailedAttempt = time.Time{}
				regionalAILastError = ""
				return finalizeRegionalRiskPayload(scores, nil, store), nil
			}
		}
	} else {
		lastErr = "SharedIntelStore unavailable"
	}

	// Fail closed: unavailable AI means no score, never an algorithmic substitute.
	regionalAILastFailedAttempt = evaluatedAt
	regionalAILastError = lastErr
	return []intelligence.RegionalRiskData{}, nil
}

// handleRegionalRiskGET serves AI-evaluated regional risks (5h cache).
func handleRegionalRiskGET(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	modelID := strings.TrimSpace(r.URL.Query().Get("model_id"))
	risks, err := EnsureAIRegionalRisks(force, modelID)
	if err != nil {
		intelligence.WriteIntelJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if risks == nil {
		risks = []intelligence.RegionalRiskData{}
	}
	// Array form for /v1/intelligence/risk (legacy HUD)
	if strings.HasSuffix(r.URL.Path, "/risk") {
		intelligence.WriteIntelJSON(w, http.StatusOK, risks)
		return
	}
	// Object form for /v1/intelligence/risks
	regionalAIEvalMu.Lock()
	lastErrCopy := regionalAILastError
	regionalAIEvalMu.Unlock()
	intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{
		"risks":                risks,
		"catalog_ids":          intelligence.RegionalRiskCatalogIDs(),
		"evaluation_ttl_hours": intelligence.RegionalAIRiskTTL.Hours(),
		"last_error":           lastErrCopy,
		"refresh_hint":         "Pass ?refresh=1 to force AI re-evaluation (otherwise max every 5h).",
	})
}
