// STATUS: DIAMANT VGT SUPREME
// Space weather analysis transport: deterministic facts block, model invocation,
// SSE event stream and the /v1/space/analysis handler.
package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"
)

func factsBlock(facts map[string]string) string {
	keys := make([]string, 0, len(facts))
	for k := range facts {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "- %s: %s\n", k, facts[k])
	}
	return b.String()
}

func marshalSpaceChatRequest(modelID, systemPrompt, userPrompt string) ([]byte, error) {
	msgObj := map[string]string{"role": "user", "content": userPrompt}
	msgBytes, err := json.Marshal(msgObj)
	if err != nil {
		return nil, err
	}
	if state != nil && state.providers != nil {
		if selected, _ := state.providers.SelectAvailable(modelID, state, false, false); selected.ID != "" {
			modelID = selected.ID
		}
	}
	chatReq := ChatRequest{
		ModelID:             modelID,
		SystemPrompt:        systemPrompt,
		Messages:            []json.RawMessage{json.RawMessage(msgBytes)},
		Temperature:         0.2,
		UseTools:            false,
		ReasoningEffort:     "low",
		ReasoningVisibility: "hidden",
	}
	return json.Marshal(chatReq)
}

func invokeSpaceChatRaw(bodyBytes []byte) (string, error) {
	if len(bodyBytes) == 0 {
		return "", fmt.Errorf("empty chat request")
	}
	if state == nil || state.providers == nil {
		return "", fmt.Errorf("chat core unavailable")
	}
	req, err := http.NewRequest(http.MethodPost, "/v1/chat", bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handleChat(rec, req)
	if rec.Code >= 400 {
		snippet := rec.Body.String()
		if len(snippet) > 200 {
			snippet = snippet[:200] + "…"
		}
		return "", fmt.Errorf("chat status %d: %s", rec.Code, snippet)
	}
	return parseInternalSSE(rec.Body.String())
}

func writeAnalysisSSE(w http.ResponseWriter, flusher http.Flusher, eventType string, payload interface{}) {
	body, err := json.Marshal(map[string]interface{}{
		"type": eventType,
		"data": payload,
		"ts":   time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return
	}
	fmt.Fprintf(w, "data: %s\n\n", body)
	if flusher != nil {
		flusher.Flush()
	}
}

// HandleSpaceAnalysis runs the multi-package pipeline and streams SSE progress events.
func HandleSpaceAnalysis(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	var req SpaceAnalysisRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid json"}`, http.StatusBadRequest)
		return
	}

	var snap SpaceWeatherResponse
	if req.Snapshot != nil {
		snap = *req.Snapshot
	} else {
		snap = buildSpaceWeatherLive(r.Context())
	}
	if strings.TrimSpace(snap.Timestamp) == "" {
		snap.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}

	packages := BuildSpaceAnalysisPackages(snap)
	risks := DeriveSpaceRiskClasses(snap)
	modelID := strings.TrimSpace(req.ModelID)

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, _ := w.(http.Flusher)

	writeAnalysisSSE(w, flusher, "pipeline", map[string]interface{}{
		"packages":     packages,
		"risk_classes": risks,
		"timestamp":    snap.Timestamp,
	})

	systemPkg := "Du bist Aethel Space Analyst. Antworte auf Deutsch, präzise, ohne Tools, ohne erfundene Messwerte. Nutze nur die gelieferten Fakten."
	intermediates := make([]SpaceIntermediateReport, 0, len(packages))

	for _, pkg := range packages {
		writeAnalysisSSE(w, flusher, "step_start", map[string]interface{}{
			"id":         pkg.ID,
			"title":      pkg.Title,
			"risk_label": pkg.RiskLabel,
			"focus":      pkg.Focus,
		})

		userPrompt := fmt.Sprintf("DATENPAKET: %s\nFOKUS: %s\nRISIKO: %s\nFAKTEN:\n%s\n\n%s",
			pkg.Title, pkg.Focus, pkg.RiskLabel, factsBlock(pkg.Facts), pkg.PromptBrief)

		body, src := "", "deterministic"
		if bodyBytes, err := marshalSpaceChatRequest(modelID, systemPkg, userPrompt); err == nil {
			if text, err := invokeSpaceChatRaw(bodyBytes); err == nil && strings.TrimSpace(text) != "" {
				body = strings.TrimSpace(text)
				src = "model"
			} else {
				body = DeterministicPackageNote(pkg, snap)
				if err != nil {
					body += fmt.Sprintf("\n\n_(Modell-Hinweis: %s — deterministischer Fallback.)_\n", truncateSpaceErr(err.Error(), 120))
				}
			}
		} else {
			body = DeterministicPackageNote(pkg, snap)
		}

		ir := SpaceIntermediateReport{
			PackageID: pkg.ID,
			Title:     pkg.Title,
			RiskLabel: pkg.RiskLabel,
			Body:      body,
			Source:    src,
		}
		intermediates = append(intermediates, ir)
		writeAnalysisSSE(w, flusher, "step_done", ir)
	}

	writeAnalysisSSE(w, flusher, "step_start", map[string]interface{}{
		"id":         "synthesis",
		"title":      "Finale Synthese",
		"risk_label": risks.Overall,
		"focus":      "Zusammenführung aller Domänenberichte",
	})

	var synthBuilder strings.Builder
	for _, ir := range intermediates {
		fmt.Fprintf(&synthBuilder, "## %s (%s)\n%s\n\n", ir.Title, ir.RiskLabel, ir.Body)
	}
	synthPrompt := fmt.Sprintf(`Erstelle eine knappe Executive-Synthese (max 12 Sätze) auf Deutsch aus den Domänenberichten.
Gesamtrisiko: %s (%d/100). Skalen: %s %s %s. IMF: %s. Aurora: %s.

Domänenberichte:
%s

Strukturiere: 1) Lagebild 2) Kritische Risiken 3) Betroffene Systeme 4) Beobachtungspunkte.
Erfinde keine neuen Messwerte.`, risks.Overall, risks.OverallScore, risks.RadioR, risks.RadiationS, risks.GeomagG, risks.WindIMF, risks.Aurora, synthBuilder.String())

	modelSynth := ""
	synthSource := "deterministic"
	if bodyBytes, err := marshalSpaceChatRequest(modelID, systemPkg, synthPrompt); err == nil {
		if text, err := invokeSpaceChatRaw(bodyBytes); err == nil && strings.TrimSpace(text) != "" {
			modelSynth = strings.TrimSpace(text)
			synthSource = "model"
		}
	}

	finalMD := BuildFinalReportMarkdown(snap, risks, intermediates, modelSynth)
	writeAnalysisSSE(w, flusher, "step_done", SpaceIntermediateReport{
		PackageID: "synthesis",
		Title:     "Finale Synthese",
		RiskLabel: risks.Overall,
		Body:      modelSynth,
		Source:    synthSource,
	})
	writeAnalysisSSE(w, flusher, "final", map[string]interface{}{
		"report":           finalMD,
		"risk_classes":     risks,
		"intermediates":    intermediates,
		"synthesis_source": synthSource,
	})
	fmt.Fprint(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func truncateSpaceErr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
