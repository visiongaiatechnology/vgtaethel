// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"go-aethel/osint"
)

// ═══════════════════════════════════════════════════════════════════════════
// SHADOW REPORT DECODING
// ═══════════════════════════════════════════════════════════════════════════
//
// The extraction requires a brace-balanced JSON object. That is correct — a partially
// decoded report is worse than none — but it means a report cut off by the output
// ceiling produces no candidate at all, which reads as "the model returned no JSON".
//
// That conflation is what these tests exist to keep out. A truncated report and a
// model that answered in prose need opposite responses: more room versus a different
// instruction.

// TestTruncatedReportIsNamedNotMistakenForProse covers the condition that was
// misdiagnosed as a model ignoring the output contract.
func TestTruncatedReportIsNamedNotMistakenForProse(t *testing.T) {
	// A report cut off in the middle: the opening braces outnumber the closing ones.
	truncated := `{"threat_level":"HIGH","summary":"Lage","situation":{"text":"Ein Absatz","regions":["DE","FR"],"links":[{"a":`

	if _, err := decodeShadowModelReport(truncated); err == nil {
		t.Fatal("a truncated report was accepted")
	} else if !strings.Contains(err.Error(), "cut off") {
		t.Errorf("a truncated report was reported as %q, which does not name the cause", err)
	}

	// Prose with no JSON at all must stay a contract violation, not a truncation.
	if _, err := decodeShadowModelReport("Ich habe die Lage geprüft und sehe keine Auffälligkeiten."); err == nil {
		t.Fatal("prose was accepted as a report")
	} else if strings.Contains(err.Error(), "cut off") {
		t.Errorf("prose was reported as a truncation: %v", err)
	}
}

// TestBalancedReportIsDecoded covers the path that must keep working: a complete
// report is returned, and the trailing-data rule still applies.
func TestBalancedReportIsDecoded(t *testing.T) {
	report := `{"threat_level":"HIGH","summary":"Lage angespannt","situation":"Ruhig","regions":[],"conflict_links":[],"forecast_matrix":[],"evidence_ids":[]}`
	decoded, err := decodeShadowModelReport(report)
	if err != nil {
		t.Fatalf("a complete report was rejected: %v", err)
	}
	if decoded.ThreatLevel != "HIGH" {
		t.Errorf("threat level is %q, want HIGH", decoded.ThreatLevel)
	}

	// A candidate that decodes but carries no identity is not a report.
	if _, err := decodeShadowModelReport(`{"unrelated":"shape"}`); err == nil {
		t.Error("an object without the report identity fields was accepted")
	}
}

// TestJSONInsideProseIsFound covers the realistic model behaviour of wrapping a report
// in a sentence or a fenced block.
func TestJSONInsideProseIsFound(t *testing.T) {
	wrapped := "Hier ist der Bericht:\n```json\n" +
		`{"threat_level":"MODERATE","summary":"Keine akute Lage","situation":"x","regions":[],"conflict_links":[],"forecast_matrix":[],"evidence_ids":[]}` +
		"\n```\nIch hoffe das hilft."
	decoded, err := decodeShadowModelReport(wrapped)
	if err != nil {
		t.Fatalf("a fenced report was not found: %v", err)
	}
	if decoded.ThreatLevel != "MODERATE" {
		t.Errorf("threat level is %q, want MODERATE", decoded.ThreatLevel)
	}
}

// TestBracesInsideStringsDoNotBreakExtraction covers the scanner rule that matters when
// a summary legitimately contains a brace.
func TestBracesInsideStringsDoNotBreakExtraction(t *testing.T) {
	report := `{"threat_level":"LOW","summary":"Nutze { und } korrekt","situation":"x","regions":[],"conflict_links":[],"forecast_matrix":[],"evidence_ids":[]}`
	decoded, err := decodeShadowModelReport(report)
	if err != nil {
		t.Fatalf("a report containing braces in a string was rejected: %v", err)
	}
	if !strings.Contains(string(decoded.Summary), "{") {
		t.Error("the brace inside the summary did not survive decoding")
	}
}

// TestExtractionPrefersACompleteObjectOverAStrayBracePair covers the ordering rule: a
// brace pair in the prose must not be the only thing found.
func TestExtractionPrefersACompleteObjectOverAStrayBracePair(t *testing.T) {
	content := "Verwende { als Oeffner und } als Schliesser.\n" +
		`{"threat_level":"LOW","summary":"ok","situation":"x","regions":[],"conflict_links":[],"forecast_matrix":[],"evidence_ids":[]}`
	candidates := extractJSONObjectCandidates(content, 16)
	if len(candidates) < 2 {
		t.Fatalf("expected the stray pair and the report, got %d candidate(s)", len(candidates))
	}
	decoded, err := decodeShadowModelReport(content)
	if err != nil {
		t.Fatalf("the report was not found behind the prose braces: %v", err)
	}
	if decoded.ThreatLevel != "LOW" {
		t.Errorf("decoded the wrong candidate: %+v", decoded)
	}
}

// TestTheReportShapeSurvivesARoundTrip guards the wire contract between the prompt and
// the decoder: every field the prompt asks for must be representable.
func TestTheReportShapeSurvivesARoundTrip(t *testing.T) {
	original := osint.ShadowReport{
		ThreatLevel: "HIGH",
		Summary:     "Lage",
		Situation:   "Situation",
		Regions:     osint.ShadowRegions{},
	}
	encoded, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("the report does not marshal: %v", err)
	}
	decoded, err := decodeShadowModelReport(string(encoded))
	if err != nil {
		t.Fatalf("a marshalled report did not decode: %v", err)
	}
	if decoded.ThreatLevel != original.ThreatLevel || decoded.Summary != original.Summary {
		t.Errorf("the round trip changed the report: %+v", decoded)
	}
}
