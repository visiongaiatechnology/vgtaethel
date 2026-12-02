// STATUS: DIAMANT VGT SUPREME
// Multi-step Space weather analysis pipeline (packages → intermediate reports → final risk report).
package handlers

import (
	"fmt"
	"strings"
)

// SpaceAnalysisPackage is one discrete telemetry domain analyzed before final synthesis.
type SpaceAnalysisPackage struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Focus       string            `json:"focus"`
	Facts       map[string]string `json:"facts"`
	RiskDomain  string            `json:"risk_domain"` // G | R | S | IMF | AURORA
	RiskLevel   int               `json:"risk_level"`  // 0-5 domain scale where applicable
	RiskLabel   string            `json:"risk_label"`
	PromptBrief string            `json:"prompt_brief"`
}

// SpaceRiskClasses are explicitly labeled risk tiers for the final report.
type SpaceRiskClasses struct {
	Overall      string `json:"overall"`       // LOW | ELEVATED | HIGH | SEVERE | EXTREME
	OverallScore int    `json:"overall_score"` // 0-100
	RadioR       string `json:"radio_r"`       // R0-R5
	RadiationS   string `json:"radiation_s"`   // S0-S5
	GeomagG      string `json:"geomag_g"`      // G0-G5
	WindIMF      string `json:"wind_imf"`      // LOW|MODERATE|HIGH|SEVERE
	Aurora       string `json:"aurora"`        // QUIET|ACTIVE|STORM|EXTREME
	Summary      string `json:"summary"`
}

// SpaceAnalysisRequest is the body for POST /v1/space/analysis.
type SpaceAnalysisRequest struct {
	ModelID  string                `json:"model_id"`
	Snapshot *SpaceWeatherResponse `json:"snapshot,omitempty"`
	Language string                `json:"language,omitempty"`
}

// SpaceIntermediateReport is retained after each package step for final synthesis.
type SpaceIntermediateReport struct {
	PackageID string `json:"package_id"`
	Title     string `json:"title"`
	RiskLabel string `json:"risk_label"`
	Body      string `json:"body"`
	Source    string `json:"source"` // model | deterministic
}

// BuildSpaceAnalysisPackages returns ordered domain packages from a weather snapshot.
// Order is fixed so the UI pipeline is deterministic and testable. A domain whose
// source delivered nothing is labelled N/A and its facts say KEINE DATEN.
func BuildSpaceAnalysisPackages(snap SpaceWeatherResponse) []SpaceAnalysisPackage {
	gLabel := scaleText(snap.GScale, "G")
	rLabel := scaleText(snap.RScale, "R")
	sLabel := scaleText(snap.SScale, "S")
	imfLevel, imfKnown := imfRiskLevel(snap)
	imfLabel := "KEINE DATEN"
	if imfKnown {
		imfLabel = imfRiskLabelFromLevel(imfLevel)
	}
	auroraLabel := auroraRiskLabel(snap)

	return []SpaceAnalysisPackage{
		{
			ID:         "geomag",
			Title:      "Geomagnetik · Kp / G / Dst",
			Focus:      "Geomagnetische Sturmstufe, Dst und Feldstatus",
			RiskDomain: "G",
			RiskLevel:  intOrZero(snap.GScale),
			RiskLabel:  gLabel,
			Facts: map[string]string{
				"kp_index":          spaceNumText(snap.KpIndex, "%.1f"),
				"kp_status":         spaceStrText(snap.KpStatus),
				"g_scale":           gLabel,
				"dst_nt":            spaceNumText(snap.DstIndex, "%.1f"),
				"dst_status":        spaceStrText(snap.DstStatus),
				"geomagnetic_field": spaceStrText(snap.GeomagneticField),
			},
			PromptBrief: "Bewerte Kp, G-Skala und Dst. Nenne Auswirkungen auf GPS, Netze und HF. 4-7 Sätze, Deutsch, faktenbasiert. Fehlende Messwerte als KEINE DATEN benennen, nicht schätzen.",
		},
		{
			ID:         "flares",
			Title:      "Flares · X-Ray / R-Skala",
			Focus:      "Röntgenfluss, Flare-Historie und Radio-Blackout-Risiko",
			RiskDomain: "R",
			RiskLevel:  intOrZero(snap.RScale),
			RiskLabel:  rLabel,
			Facts: map[string]string{
				"xray_class":       spaceStrText(snap.SolarXRayFlux),
				"xray_flux":        spaceNumText(snap.XRayFlux, "%.3e"),
				"r_scale":          rLabel,
				"flare_max_72h":    spaceStrText(snap.FlareMax72h),
				"flare_last_class": spaceStrText(snap.FlareLastClass),
				"flare_last_time":  spaceStrText(snap.FlareLastTime),
				"sunspot_count":    spaceIntText(snap.SunspotCount),
			},
			PromptBrief: "Bewerte aktuellen X-Ray-Fluss, R-Skala und Flare-Historie. Radio-Blackout-Risiko klar benennen. 4-7 Sätze, Deutsch. Fehlende Messwerte als KEINE DATEN benennen, nicht schätzen.",
		},
		{
			ID:         "protons",
			Title:      "Protonen · S-Skala",
			Focus:      "Solar energetic particles und Radiation Storms",
			RiskDomain: "S",
			RiskLevel:  intOrZero(snap.SScale),
			RiskLabel:  sLabel,
			Facts: map[string]string{
				"proton_flux_10mev": spaceNumText(snap.ProtonFlux10MeV, "%.2f"),
				"s_scale":           sLabel,
				"prob_proton":       spaceProbText(snap.ProbProton),
			},
			PromptBrief: "Bewerte Protonenfluss ≥10 MeV und S-Skala. Satelliten-/Polarflug-Risiken. 4-7 Sätze, Deutsch. Fehlende Messwerte als KEINE DATEN benennen, nicht schätzen.",
		},
		{
			ID:         "wind_imf",
			Title:      "Sonnenwind · IMF Bt/Bz",
			Focus:      "Solar wind speed/density und interplanetares Magnetfeld",
			RiskDomain: "IMF",
			RiskLevel:  imfLevel,
			RiskLabel:  imfLabel,
			Facts: map[string]string{
				"wind_km_s": spaceNumText(snap.SolarWindSpeed, "%.0f"),
				"density":   spaceNumText(snap.SolarWindDensity, "%.1f"),
				"bt_nt":     spaceNumText(snap.BtTotal, "%.1f"),
				"bz_nt":     spaceNumText(snap.BzVector, "%.1f"),
			},
			PromptBrief: "Bewerte Wind, Dichte, Bt und Bz (Süd/Nord). Coupling-Potenzial mit Magnetosphäre. 4-7 Sätze, Deutsch. Fehlende Messwerte als KEINE DATEN benennen, nicht schätzen.",
		},
		{
			ID:         "aurora",
			Title:      "Aurora · Sichtbarkeit",
			Focus:      "Polarlicht-Oval, Hemispheric Power und Mitteleuropa-Outlook",
			RiskDomain: "AURORA",
			RiskLevel:  auroraRiskLevel(snap),
			RiskLabel:  auroraLabel,
			Facts: map[string]string{
				"activity":       spaceStrText(snap.AuroraActivity),
				"min_lat":        spaceStrText(snap.AuroraMinLat),
				"confidence":     spaceIntText(snap.AuroraConfidence),
				"hemispheric_gw": spaceNumText(snap.AuroraHemispheric, "%.1f"),
				"geo_forecast":   spaceStrText(snap.GeoForecast),
			},
			PromptBrief: "Bewerte Aurora-Lage und Sichtbarkeit für hohe/mittlere Breiten inkl. Mitteleuropa-Chance. 4-7 Sätze, Deutsch. Fehlende Messwerte als KEINE DATEN benennen, nicht schätzen.",
		},
	}
}

// scaleText renders an optional NOAA scale value without inventing a zero.
func scaleText(value *int, prefix string) string {
	if value == nil {
		return "N/A"
	}
	return fmt.Sprintf("%s%d", prefix, clampScale(*value))
}

func intOrZero(value *int) int {
	if value == nil {
		return 0
	}
	return clampScale(*value)
}

// DeriveSpaceRiskClasses computes explicit risk tiers from the snapshot scales and
// telemetry. Missing domains contribute nothing: they are labelled N/A rather than
// being treated as "quiet" (which would be an invented assessment).
func DeriveSpaceRiskClasses(snap SpaceWeatherResponse) SpaceRiskClasses {
	knownDomains := 0
	for _, field := range []string{
		"kp_index", "solar_wind_speed_km_s", "bt_total_nt", "bz_vector_nt",
		"dst_index_nt", "xray_flux", "proton_flux_10mev", "aurora_north_power_gw",
	} {
		if fieldOKFromSnapshot(snap, field) {
			knownDomains++
		}
	}
	if knownDomains == 0 {
		return SpaceRiskClasses{
			Overall:    "UNBEKANNT",
			RadioR:     "N/A",
			RadiationS: "N/A",
			GeomagG:    "N/A",
			WindIMF:    "KEINE DATEN",
			Aurora:     "KEINE DATEN",
			Summary:    "Keine Weltraumwetter-Telemetrie verfügbar — es wird bewusst kein Risiko geschätzt.",
		}
	}

	r := intOrZero(snap.RScale)
	s := intOrZero(snap.SScale)
	g := intOrZero(snap.GScale)
	imf, imfKnown := imfRiskLevel(snap)
	imfLabel := "KEINE DATEN"
	if imfKnown {
		imfLabel = imfRiskLabelFromLevel(imf)
	}
	imfContribution := 0
	if imfKnown {
		imfContribution = imf * 8
	}
	auroraContribution := auroraRiskLevel(snap) * 6

	score := r*12 + s*12 + g*14 + imfContribution + auroraContribution
	if score > 100 {
		score = 100
	}
	overall := "LOW"
	switch {
	case score >= 80 || g >= 5 || r >= 4 || s >= 4:
		overall = "EXTREME"
	case score >= 60 || g >= 3 || r >= 3 || s >= 3:
		overall = "SEVERE"
	case score >= 40 || g >= 2 || r >= 2 || s >= 2 || imf >= 3:
		overall = "HIGH"
	case score >= 20 || g >= 1 || r >= 1 || s >= 1 || imf >= 2 || auroraRiskLevel(snap) >= 2:
		overall = "ELEVATED"
	}

	summary := fmt.Sprintf("Gesamt %s (%d/100) · %s · %s · %s · IMF %s · Aurora %s",
		overall, score, scaleText(snap.RScale, "R"), scaleText(snap.SScale, "S"),
		scaleText(snap.GScale, "G"), imfLabel, auroraRiskLabel(snap))
	if knownDomains < 5 {
		summary += " · Teilquellen fehlen (Risiko nur aus verfügbaren Messwerten)"
	}

	return SpaceRiskClasses{
		Overall:      overall,
		OverallScore: score,
		RadioR:       scaleText(snap.RScale, "R"),
		RadiationS:   scaleText(snap.SScale, "S"),
		GeomagG:      scaleText(snap.GScale, "G"),
		WindIMF:      imfLabel,
		Aurora:       auroraRiskLabel(snap),
		Summary:      summary,
	}
}

// DeterministicPackageNote is the fallback narrative when no LLM is available.
func DeterministicPackageNote(pkg SpaceAnalysisPackage, snap SpaceWeatherResponse) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### %s\n", pkg.Title)
	fmt.Fprintf(&b, "**Domänenrisiko:** %s (Stufe %d)\n\n", pkg.RiskLabel, pkg.RiskLevel)
	fmt.Fprintf(&b, "%s\n\n", pkg.Focus)
	b.WriteString("**Messwerte:**\n")
	// Stable order for tests: sort-like by writing known keys first then rest is ok via range
	keys := make([]string, 0, len(pkg.Facts))
	for k := range pkg.Facts {
		keys = append(keys, k)
	}
	// simple insertion sort for stable output
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	for _, k := range keys {
		fmt.Fprintf(&b, "- `%s`: %s\n", k, pkg.Facts[k])
	}
	b.WriteString("\n_Deterministische Auswertung aus dem aktuellen Weltraumwetter-Snapshot (ohne Modellnarrativ)._\n")
	return b.String()
}

// BuildFinalReportMarkdown assembles intermediate package reports + risk classes into one document.
func BuildFinalReportMarkdown(snap SpaceWeatherResponse, risks SpaceRiskClasses, intermediates []SpaceIntermediateReport, modelSynthesis string) string {
	var b strings.Builder
	b.WriteString("# Weltraumwetter · Finaler Lagebericht\n\n")
	fmt.Fprintf(&b, "**Stand Snapshot:** %s  \n", snap.Timestamp)
	fmt.Fprintf(&b, "**Gesamtrisiko:** `%s` · Score **%d/100**  \n", risks.Overall, risks.OverallScore)
	fmt.Fprintf(&b, "**NOAA-Skalen:** `%s` · `%s` · `%s`  \n", risks.RadioR, risks.RadiationS, risks.GeomagG)
	fmt.Fprintf(&b, "**IMF/Wind:** `%s` · **Aurora:** `%s`  \n\n", risks.WindIMF, risks.Aurora)
	fmt.Fprintf(&b, "> %s\n\n", risks.Summary)

	b.WriteString("## Risikoklassen\n\n")
	b.WriteString("| Domäne | Klasse |\n|---|---|\n")
	fmt.Fprintf(&b, "| Gesamt | **%s** (%d/100) |\n", risks.Overall, risks.OverallScore)
	fmt.Fprintf(&b, "| Radio Blackouts | **%s** |\n", risks.RadioR)
	fmt.Fprintf(&b, "| Solar Radiation | **%s** |\n", risks.RadiationS)
	fmt.Fprintf(&b, "| Geomagnetic Storms | **%s** |\n", risks.GeomagG)
	fmt.Fprintf(&b, "| Solar Wind / IMF | **%s** |\n", risks.WindIMF)
	fmt.Fprintf(&b, "| Aurora | **%s** |\n\n", risks.Aurora)

	b.WriteString("## Zwischenberichte der Datenpakete\n\n")
	for i, ir := range intermediates {
		fmt.Fprintf(&b, "### %d. %s · `%s`\n\n", i+1, ir.Title, ir.RiskLabel)
		b.WriteString(strings.TrimSpace(ir.Body))
		b.WriteString("\n\n")
	}

	if strings.TrimSpace(modelSynthesis) != "" {
		b.WriteString("## Synthese (KI)\n\n")
		b.WriteString(strings.TrimSpace(modelSynthesis))
		b.WriteString("\n")
	} else {
		b.WriteString("## Synthese\n\n")
		b.WriteString("Die Domänenberichte oben fassen die aktuelle Lage. ")
		fmt.Fprintf(&b, "Maßgeblich ist das Gesamtrisiko **%s** mit G/R/S = %s/%s/%s. ",
			risks.Overall, risks.GeomagG, risks.RadioR, risks.RadiationS)
		b.WriteString("Handlungsempfehlung: kritische Infrastruktur und Navigation bei HIGH+ beobachten; Aurora-Chancen an Min-Breite und Kp koppeln.\n")
	}
	return b.String()
}

func clampScale(v int) int {
	if v < 0 {
		return 0
	}
	if v > 5 {
		return 5
	}
	return v
}

// imfRiskLevel derives an IMF/wind risk level. ok=false means the inputs were not
// delivered by a source, which must not be scored as "low risk".
func imfRiskLevel(snap SpaceWeatherResponse) (level int, ok bool) {
	windKnown := fieldOKFromSnapshot(snap, "solar_wind_speed_km_s") && snap.SolarWindSpeed != nil
	btKnown := fieldOKFromSnapshot(snap, "bt_total_nt") && snap.BtTotal != nil
	bzKnown := fieldOKFromSnapshot(snap, "bz_vector_nt") && snap.BzVector != nil
	if !windKnown && !btKnown && !bzKnown {
		return 0, false
	}
	wind, bt, bz := 0.0, 0.0, 0.0
	if windKnown {
		wind = *snap.SolarWindSpeed
	}
	if btKnown {
		bt = *snap.BtTotal
	}
	if bzKnown {
		bz = *snap.BzVector
	}
	if wind >= 500 {
		level = 1
	}
	if wind >= 600 || bt >= 15 {
		level = 2
	}
	if wind >= 700 || bt >= 25 || bz <= -10 {
		level = 3
	}
	if bz <= -15 && bt >= 20 {
		level = 4
	}
	if bz <= -20 && wind >= 700 {
		level = 5
	}
	return level, true
}

func imfRiskLabelFromLevel(level int) string {
	switch level {
	case 0, 1:
		return "LOW"
	case 2:
		return "MODERATE"
	case 3:
		return "HIGH"
	default:
		return "SEVERE"
	}
}

func auroraRiskLevel(snap SpaceWeatherResponse) int {
	kpKnown := fieldOKFromSnapshot(snap, "kp_index") && snap.KpIndex != nil
	gKnown := fieldOKFromSnapshot(snap, "g_scale") && snap.GScale != nil
	if !kpKnown && !gKnown {
		return 0
	}
	kp := 0.0
	if kpKnown {
		kp = *snap.KpIndex
	}
	g := 0
	if gKnown {
		g = *snap.GScale
	}
	switch {
	case g >= 4 || kp >= 7:
		return 4
	case g >= 2 || kp >= 5:
		return 3
	case g >= 1 || kp >= 4:
		return 2
	case kp >= 3:
		return 1
	default:
		return 0
	}
}

func auroraRiskLabel(snap SpaceWeatherResponse) string {
	if !fieldOKFromSnapshot(snap, "kp_index") || snap.KpIndex == nil {
		return "KEINE DATEN"
	}
	switch auroraRiskLevel(snap) {
	case 0:
		return "QUIET"
	case 1, 2:
		return "ACTIVE"
	case 3:
		return "STORM"
	default:
		return "EXTREME"
	}
}
