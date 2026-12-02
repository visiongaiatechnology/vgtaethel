// STATUS: DIAMANT VGT SUPREME
// Space weather derivations. Every value here is explicitly derived from a measured
// upstream value and is reported as `derived` in the snapshot field map. Nothing is
// estimated: a missing input produces a missing output.
package handlers

import "context"

// buildSpaceWeatherLive assembles a snapshot for request-scoped callers (analysis
// pipeline). It uses the same bounded, source-attributed fetch path as the handler.
func buildSpaceWeatherLive(ctx context.Context) SpaceWeatherResponse {
	return buildSpaceWeatherSnapshot(ctx, spaceBuildOptions{})
}

// applyKpDerived maps a measured Kp to the standard NOAA G-scale classification.
func applyKpDerived(resp *SpaceWeatherResponse, kp float64) {
	g := 0
	status := "RUHIG"
	field := "STABIL / UNGESTÖRT"
	aurora := "RUHIG"
	switch {
	case kp >= 9:
		g, status, field, aurora = 5, "EXTREM (G5)", "EXTREM GESTÖRT", "EXTREM"
	case kp >= 8:
		g, status, field, aurora = 4, "STURM (G4)", "STARK GESTÖRT", "EXTREM"
	case kp >= 7:
		g, status, field, aurora = 3, "STURM (G3)", "STARK GESTÖRT", "STARK"
	case kp >= 6:
		g, status, field, aurora = 2, "STURM (G2)", "GESTÖRT", "STURM"
	case kp >= 5:
		g, status, field, aurora = 1, "STURM (G1)", "GESTÖRT", "STURM"
	case kp >= 4:
		g, status, field, aurora = 0, "AKTIV", "LEICHT GESTÖRT", "AKTIV"
	}
	resp.GScale = sp(g)
	resp.KpStatus = sp(status)
	resp.GeomagneticField = sp(field)
	resp.AuroraActivity = sp(aurora)
	resp.GeoForecast = sp(geoOutlookFromKp(kp))
}

// geoOutlookFromKp is a classification of the current Kp, not a forecast model.
func geoOutlookFromKp(kp float64) string {
	switch {
	case kp >= 6:
		return "STORM"
	case kp >= 5:
		return "STORM RISK"
	case kp >= 4:
		return "UNSETTLED"
	default:
		return "QUIET"
	}
}

// rScaleFromFlux maps a measured GOES 0.1-0.8 nm flux to the NOAA R scale.
func rScaleFromFlux(flux float64) int {
	switch {
	case flux >= 2e-3:
		return 5
	case flux >= 1e-3:
		return 4
	case flux >= 1e-4:
		return 3
	case flux >= 5e-5:
		return 2
	case flux >= 1e-5:
		return 1
	default:
		return 0
	}
}

// sScaleFromProton maps a measured ≥10 MeV proton flux to the NOAA S scale.
func sScaleFromProton(flux float64) int {
	switch {
	case flux >= 1e5:
		return 5
	case flux >= 1e4:
		return 4
	case flux >= 1e3:
		return 3
	case flux >= 100:
		return 2
	case flux >= 10:
		return 1
	default:
		return 0
	}
}

// dstStatus classifies a measured Dst value.
func dstStatus(dst float64) string {
	switch {
	case dst <= -200:
		return "SUPERSTORM"
	case dst <= -100:
		return "STORM"
	case dst <= -50:
		return "MODERATE"
	case dst <= -30:
		return "UNSETTLED"
	default:
		return "QUIET"
	}
}
