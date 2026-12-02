package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"

	"go-aethel/agent"
	"go-aethel/osint"
)

func executeShadowModel(modelID, systemPrompt, userContent string) (osint.ShadowReport, error) {
	requestedExplicitly := strings.TrimSpace(modelID) != ""
	resolvedID := agent.ResolveRuntimeModel(modelID, false, false)
	if strings.TrimSpace(resolvedID) == "" {
		return osint.ShadowReport{}, errors.New("no configured model is available for the SHADOW analysis")
	}
	report, err := runShadowModelOnce(resolvedID, systemPrompt, userContent)
	if err == nil || requestedExplicitly {
		return report, err
	}
	lowerErr := strings.ToLower(err.Error())
	if !strings.Contains(lowerErr, "401") && !strings.Contains(lowerErr, "invalid_api_key") && !strings.Contains(lowerErr, "unauthorized") {
		return report, err
	}
	failedFamily := riskProviderFamily(resolvedID)
	for _, candidate := range collectConfiguredRiskModels("") {
		if candidate == resolvedID || riskProviderFamily(candidate) == failedFamily {
			continue
		}
		if fallbackReport, fbErr := runShadowModelOnce(candidate, systemPrompt, userContent); fbErr == nil {
			if shadowService != nil {
				_ = shadowService.SetPreferredModel(candidate)
			}
			return fallbackReport, nil
		} else if fbMsg := strings.ToLower(fbErr.Error()); strings.Contains(fbMsg, "401") || strings.Contains(fbMsg, "invalid_api_key") {
			continue
		} else {
			return fallbackReport, fbErr
		}
	}
	return report, err
}

func runShadowModelOnce(modelID, systemPrompt, userContent string) (osint.ShadowReport, error) {
	message, _ := json.Marshal(map[string]string{"role": "user", "content": userContent})
	// The analysis asks for deep reasoning AND a structured report, so the output ceiling
	// has to leave room for the report after the thinking. Without it the reasoning can
	// consume the whole budget and the model returns empty content, which reads as a
	// failed analysis rather than a starved one.
	// StructuredJSON is kept: the prompt demands valid JSON and the vendor-level flag
	// enforces the same contract, so removing it would be a behaviour change made on a
	// hypothesis that was tested and did not hold.
	request := ChatRequest{ModelID: modelID, Messages: []json.RawMessage{message}, SystemPrompt: systemPrompt, Temperature: 0.2, UseTools: false, ReasoningEffort: "high", ReasoningVisibility: "hidden", TextOnly: true, StructuredJSON: true, MaxTokens: shadowAnalysisMaxTokens}
	body, err := json.Marshal(request)
	if err != nil {
		return osint.ShadowReport{}, err
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handleChat(rec, req)
	if rec.Code >= 400 {
		return osint.ShadowReport{}, fmt.Errorf("SHADOW model returned HTTP %d", rec.Code)
	}
	parsed := agent.ParseAgentSSE(rec.Body.String())
	if parsed.Err != nil {
		return osint.ShadowReport{}, parsed.Err
	}
	if strings.TrimSpace(parsed.Text) == "" {
		// An empty report is otherwise an unexplained condition. The facts that
		// distinguish its causes are attached here so the next occurrence explains
		// itself: a model that reasoned and was cut off looks nothing like a model that
		// refused, and both look like "no content" from the outside.
		return osint.ShadowReport{}, fmt.Errorf(
			"the model returned no report content (reasoning %d chars, prompt %d tokens, completion %d tokens)",
			len([]rune(parsed.Thinking)), parsed.InputTokens, parsed.OutputTokens)
	}
	return decodeShadowModelReport(parsed.Text)
}

func decodeShadowModelReport(content string) (osint.ShadowReport, error) {
	content = strings.TrimSpace(content)
	// The two causes are separated because they need different responses. An empty
	// response means the model produced nothing usable and the batch should be retried
	// with a different model; an oversized one means the model ignored the output
	// contract. Reporting both as one message made the log undiagnosable.
	if len(content) == 0 {
		return osint.ShadowReport{}, errors.New("the model returned no report content")
	}
	if len(content) > 512<<10 {
		return osint.ShadowReport{}, errors.New("the model returned a report above the 512 KiB boundary")
	}
	candidates := extractJSONObjectCandidates(content, 16)
	if len(candidates) == 0 {
		// No balanced object was found. The two ways that happens need different
		// responses: prose means the model ignored the contract, an unbalanced brace
		// means the report was cut off by the output ceiling and the same prompt will
		// succeed with more room. Reporting both as "no JSON" hides a fixable condition.
		if opens, closes := strings.Count(content, "{"), strings.Count(content, "}"); opens > closes {
			return osint.ShadowReport{}, fmt.Errorf(
				"the report was cut off before it closed (%d opening against %d closing braces, %d characters received)",
				opens, closes, len(content))
		}
		return osint.ShadowReport{}, errors.New("SHADOW model returned no structured JSON object")
	}
	var lastErr error
	for _, candidate := range candidates {
		var report osint.ShadowReport
		decoder := json.NewDecoder(strings.NewReader(candidate))
		if err := decoder.Decode(&report); err != nil {
			lastErr = err
			continue
		}
		var trailing any
		if err := decoder.Decode(&trailing); err != io.EOF {
			lastErr = errors.New("trailing structured data")
			continue
		}
		if strings.TrimSpace(report.ThreatLevel) == "" || strings.TrimSpace(string(report.Summary)) == "" {
			lastErr = errors.New("missing report identity fields")
			continue
		}
		return report, nil
	}
	if lastErr != nil {
		message := lastErr.Error()
		if len(message) > 180 {
			message = message[:180]
		}
		return osint.ShadowReport{}, fmt.Errorf("SHADOW model returned invalid structured JSON: %s", message)
	}
	return osint.ShadowReport{}, errors.New("SHADOW model returned no structured JSON object")
}

func extractJSONObjectCandidates(content string, maximum int) []string {
	if maximum < 1 {
		return nil
	}
	result := make([]string, 0, min(maximum, 4))
	start, depth := -1, 0
	inString, escaped := false, false
	for index := 0; index < len(content); index++ {
		char := content[index]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if char == '\\' {
				escaped = true
				continue
			}
			if char == '"' {
				inString = false
			}
			continue
		}
		if char == '"' && depth > 0 {
			inString = true
			continue
		}
		switch char {
		case '{':
			if depth == 0 {
				start = index
			}
			depth++
		case '}':
			if depth == 0 {
				continue
			}
			depth--
			if depth == 0 && start >= 0 {
				result = append(result, content[start:index+1])
				start = -1
				if len(result) == maximum {
					return result
				}
			}
		}
	}
	return result
}

func handleShadowExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		shadowMethodNotAllowed(w)
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}
	var found *osint.ShadowReport
	for _, report := range shadowService.Reports() {
		if report.ID == id {
			copy := report
			found = &copy
			break
		}
	}
	if found == nil {
		http.Error(w, "report not found", http.StatusNotFound)
		return
	}
	filename := "shadow-" + strconv.FormatInt(found.CreatedAt.Unix(), 10)
	if format == "markdown" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`.md"`)
		_, _ = w.Write([]byte(shadowReportMarkdown(*found)))
		return
	}
	if format != "json" {
		http.Error(w, "invalid export format", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`.json"`)
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(found)
}

func shadowReportMarkdown(report osint.ShadowReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# SHADOW INTELLIGENCE DOSSIER\n\n**Threat:** %s  \n**Created:** %s  \n**SHA-256:** `%s`\n\n## Executive Summary\n\n%s\n\n## Tactical Situation\n\n%s\n\n## Cui Bono\n\n%s\n\n## Strategic Reality\n\n%s\n\n## Divergences\n\n%s\n\n## Confirmed Vectors\n\n%s\n\n## Regional Assessments\n", report.ThreatLevel, report.CreatedAt.Format(time.RFC3339), report.ContentSHA256, report.Summary, report.Situation, report.CuiBono, report.StrategicReality, report.Divergences, report.ConfirmedVectors)
	for _, region := range report.Regions {
		fmt.Fprintf(&b, "- **%s** security=%d confidence=%d conflict=%s — %s\n", region.RegionName, region.SecurityScore, region.Confidence, region.ConflictLevel, region.Assessment)
	}
	b.WriteString("\n## Directed Conflict Vectors\n")
	for _, link := range report.ConflictLinks {
		fmt.Fprintf(&b, "- **%s → %s** action=%s confidence=%d — %s\n", link.AttackerName, link.TargetName, link.Action, link.Confidence, link.Assessment)
	}
	b.WriteString("\n## 72h Forecast Matrix\n")
	for _, forecast := range report.Forecasts {
		fmt.Fprintf(&b, "- **%s / %s / %s** probability=%d instruments=%s — %s\n", forecast.Sector, forecast.Horizon, forecast.Direction, forecast.Probability, strings.Join([]string(forecast.Instruments), ", "), forecast.Prediction)
	}
	b.WriteString("\n## Sphere Market Pulse Snapshot\n")
	for _, point := range report.MarketSnapshot {
		fmt.Fprintf(&b, "- **%s** %.6f %s change24h=%+.2f%% observed=%s source=%s\n", point.Symbol, point.Price, point.Currency, point.Change24H, point.ObservedAt.Format(time.RFC3339), point.Source)
	}
	return b.String()
}
