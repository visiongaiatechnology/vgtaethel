// STATUS: DIAMANT VGT SUPREME
// Source dispatch and NOAA SWPC / GFZ parsers. Every wire format here was
// verified against a real captured response (see handlers/testdata/space/*).
// A parser rejects a payload it cannot fully attribute instead of filling a
// field with a fallback number. The RU/CN parsers live in space_sources_ru_cn.go.
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// spaceSourceOutcome is the result of one source fetch.
type spaceSourceOutcome struct {
	Status  SpaceSourceStatus
	Data    SpaceSourceData
	HasData bool
}

// fetchSpaceSource dispatches one upstream fetch with its own bounded context.
// Every source — primary, fallback or adapter — goes through its registered
// verified parser; there is no availability-only mode that could claim data.
func fetchSpaceSource(ctx context.Context, spec spaceSourceSpec, sourceURL string, client *http.Client, now time.Time) spaceSourceOutcome {
	started := time.Now().UTC()
	status := SpaceSourceStatus{
		ID:         spec.ID,
		Label:      spec.Label,
		Provider:   spec.Provider,
		Role:       spec.Role,
		Configured: true,
		FetchedAt:  started.Format(time.RFC3339),
	}

	body, statusCode, err := spaceHTTPGet(ctx, client, sourceURL)
	status.LatencyMS = time.Since(started).Milliseconds()
	status.HTTPStatus = statusCode
	status.Bytes = int64(len(body))
	if err != nil {
		status.State, status.Detail = spaceClassifyError(err)
		return spaceSourceOutcome{Status: status}
	}
	if statusCode != http.StatusOK {
		status.State = SpaceSourceUnreachable
		status.Detail = "Upstream antwortet mit HTTP " + strconv.Itoa(statusCode)
		return spaceSourceOutcome{Status: status}
	}

	adapter, ok := spaceSourceParsers[spec.ID]
	if !ok {
		status.State = SpaceSourceNotConfigured
		status.Detail = "kein Parser für diese Quelle registriert"
		return spaceSourceOutcome{Status: status}
	}
	data, parseErr := adapter(body)
	if parseErr != nil {
		status.State = SpaceSourceInvalid
		status.Detail = "Antwort nicht auswertbar: " + parseErr.Error()
		return spaceSourceOutcome{Status: status}
	}
	if !hasAnyMeasurement(data) {
		status.State = SpaceSourceInvalid
		status.Detail = "Antwort enthielt keine gültigen Messwerte"
		return spaceSourceOutcome{Status: status}
	}
	status.State = SpaceSourceOK
	status.UpdatedAt = data.UpdatedAt
	status.Detail = "Messwerte übernommen"
	if spec.MaxDataAge > 0 && !now.IsZero() {
		if updated, createdAtErr := time.Parse(time.RFC3339, data.UpdatedAt); createdAtErr == nil {
			if now.Sub(updated) > spec.MaxDataAge {
				status.Stale = true
				status.Detail = "Messwerte übernommen — Produkt-Zeitstempel ist älter als das Aktualisierungsfenster; als veraltet markiert"
			}
		}
	}
	return spaceSourceOutcome{Status: status, Data: data, HasData: true}
}

// spaceSourceParsers maps a source id to its verified parser. A source without an
// entry is reported as not_configured, never as ok without measurements.
var spaceSourceParsers = map[string]func([]byte) (SpaceSourceData, error){
	"noaa_kp":          parseSWPCKp,
	"gfz_kp":           parseGFZKp,
	"noaa_plasma":      parseRTSWPlasma,
	"noaa_mag":         parseRTSWMag,
	"noaa_xray":        parseXRay,
	"noaa_proton":      parseProtons,
	"noaa_ssn":         parseSSN,
	"noaa_dst":         parseDst,
	"noaa_ovation":     parseOvation,
	"ru_space_weather": parseIKIAuroralOvalBoundaries,
	"cn_space_weather": parseNCSWDailyReport,
}

func hasAnyMeasurement(data SpaceSourceData) bool {
	return data.Kp != nil || data.WindSpeed != nil || data.WindDensity != nil ||
		data.Bt != nil || data.Bz != nil || data.XRayFlux != nil ||
		data.ProtonFlux != nil || data.Sunspot != nil || data.Dst != nil ||
		data.AuroraNorth != nil || data.AuroraSouth != nil ||
		data.AuroraMinLat != nil || data.ProbMClass != nil ||
		data.ProbXClass != nil || data.ProbProton != nil
}

// sortedSeries orders samples chronologically by their source time tag.
func sortedSeries(series []SeriesPoint) []SeriesPoint {
	sort.SliceStable(series, func(i, j int) bool { return series[i].T < series[j].T })
	return series
}

func validMeasured(value *float64, min, max float64) *float64 {
	if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) || *value < min || *value > max {
		return nil
	}
	return value
}

// parseSWPCKp reads the SWPC 1-minute estimated Kp stream (real capture:
// array of {time_tag, kp_index, estimated_kp, kp}).
func parseSWPCKp(body []byte) (SpaceSourceData, error) {
	var rows []struct {
		TimeTag     string   `json:"time_tag"`
		KpIndex     *float64 `json:"kp_index"`
		EstimatedKp *float64 `json:"estimated_kp"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return SpaceSourceData{}, errors.New("Kp-JSON ungültig")
	}
	data := SpaceSourceData{}
	for _, row := range rows {
		value := validMeasured(row.EstimatedKp, 0, 9)
		if value == nil {
			value = validMeasured(row.KpIndex, 0, 9)
		}
		if value == nil {
			continue
		}
		data.KpSeries = append(data.KpSeries, SeriesPoint{T: row.TimeTag, V: *value})
	}
	if len(data.KpSeries) == 0 {
		return SpaceSourceData{}, errors.New("keine gültigen Kp-Werte")
	}
	data.KpSeries = sortedSeries(data.KpSeries)
	latest := data.KpSeries[len(data.KpSeries)-1]
	data.Kp = sp(latest.V)
	data.UpdatedAt = latest.T
	return data, nil
}

// parseGFZKp reads the GFZ Potsdam operational Kp nowcast text file. Verified
// format: one whitespace-separated row per three-hour interval; field 7 is Kp;
// negative Kp values are "not yet available" placeholders and are rejected.
func parseGFZKp(body []byte) (SpaceSourceData, error) {
	data := SpaceSourceData{}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 8 {
			continue
		}
		kp, err := strconv.ParseFloat(fields[7], 64)
		if err != nil || kp < 0 || kp > 9 {
			continue
		}
		hour, err := strconv.ParseFloat(strings.TrimSuffix(fields[3], ".0"), 64)
		if err != nil {
			continue
		}
		tag := fmt.Sprintf("%s-%s-%sT%02d:00:00Z", fields[0], fields[1], fields[2], int(hour))
		data.KpSeries = append(data.KpSeries, SeriesPoint{T: tag, V: kp})
	}
	if len(data.KpSeries) == 0 {
		return SpaceSourceData{}, errors.New("keine gültigen GFZ-Kp-Zeilen")
	}
	data.KpSeries = sortedSeries(data.KpSeries)
	latest := data.KpSeries[len(data.KpSeries)-1]
	data.Kp = sp(latest.V)
	data.UpdatedAt = latest.T
	return data, nil
}

// parseRTSWPlasma reads the SWPC real-time solar wind JSON (verified: newest row
// first, multiple spacecraft interleaved, nullable measurement fields).
func parseRTSWPlasma(body []byte) (SpaceSourceData, error) {
	var rows []struct {
		TimeTag string   `json:"time_tag"`
		Active  bool     `json:"active"`
		Speed   *float64 `json:"proton_speed"`
		Density *float64 `json:"proton_density"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return SpaceSourceData{}, errors.New("Plasma-JSON ungültig")
	}
	data := SpaceSourceData{}
	bestTag := ""
	var bestSpeed, bestDensity *float64
	bestActive := false
	for _, row := range rows {
		speed := validMeasured(row.Speed, 150, 2500)
		if speed == nil {
			continue
		}
		data.WindSeries = append(data.WindSeries, SeriesPoint{T: row.TimeTag, V: *speed})
		newer := row.TimeTag > bestTag || (row.TimeTag == bestTag && row.Active && !bestActive)
		if newer {
			bestTag = row.TimeTag
			bestSpeed = speed
			bestDensity = validMeasured(row.Density, 0, 10000)
			bestActive = row.Active
		}
	}
	if len(data.WindSeries) == 0 {
		return SpaceSourceData{}, errors.New("keine gültigen Sonnenwind-Messwerte")
	}
	data.WindSeries = sortedSeries(data.WindSeries)
	data.WindSpeed = bestSpeed
	data.WindDensity = bestDensity
	data.UpdatedAt = bestTag
	return data, nil
}

// parseRTSWMag reads the SWPC real-time magnetometer JSON (verified field names).
func parseRTSWMag(body []byte) (SpaceSourceData, error) {
	var rows []struct {
		TimeTag string   `json:"time_tag"`
		Active  bool     `json:"active"`
		Bt      *float64 `json:"bt"`
		BzGSM   *float64 `json:"bz_gsm"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return SpaceSourceData{}, errors.New("Magnetometer-JSON ungültig")
	}
	data := SpaceSourceData{}
	bestTag := ""
	var bestBt, bestBz *float64
	bestActive := false
	for _, row := range rows {
		bz := validMeasured(row.BzGSM, -200, 200)
		if bz == nil {
			continue
		}
		data.MagSeries = append(data.MagSeries, SeriesPoint{T: row.TimeTag, V: *bz})
		newer := row.TimeTag > bestTag || (row.TimeTag == bestTag && row.Active && !bestActive)
		if newer {
			bestTag = row.TimeTag
			bestBz = bz
			bestBt = validMeasured(row.Bt, 0, 500)
			bestActive = row.Active
		}
	}
	if len(data.MagSeries) == 0 {
		return SpaceSourceData{}, errors.New("keine gültigen IMF-Messwerte")
	}
	data.MagSeries = sortedSeries(data.MagSeries)
	data.Bt = bestBt
	data.Bz = bestBz
	data.UpdatedAt = bestTag
	return data, nil
}

// parseXRay reads the GOES 3-day X-ray product. The 0.1-0.8 nm channel is the
// flare channel; other energy bands are rejected rather than mixed in.
func parseXRay(body []byte) (SpaceSourceData, error) {
	var rows []struct {
		TimeTag string   `json:"time_tag"`
		Flux    *float64 `json:"flux"`
		Energy  string   `json:"energy"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return SpaceSourceData{}, errors.New("Röntgen-JSON ungültig")
	}
	type sample struct {
		t    string
		flux float64
	}
	var samples []sample
	for _, row := range rows {
		if strings.TrimSpace(row.Energy) != "0.1-0.8nm" {
			continue
		}
		if row.Flux == nil || math.IsNaN(*row.Flux) || *row.Flux <= 0 {
			continue
		}
		samples = append(samples, sample{t: row.TimeTag, flux: *row.Flux})
	}
	if len(samples) == 0 {
		return SpaceSourceData{}, errors.New("kein 0.1-0.8 nm Kanal enthalten")
	}
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].t < samples[j].t })
	latest := samples[len(samples)-1]
	data := SpaceSourceData{}
	data.XRayFlux = sp(latest.flux)
	class := flareClassText(latest.flux)
	data.XRayClass = &class
	data.UpdatedAt = latest.t
	maxFlux := 0.0
	for _, item := range samples {
		if item.flux > maxFlux {
			maxFlux = item.flux
		}
	}
	maxClass := flareClassText(maxFlux)
	data.FlareMaxClass = &maxClass
	// Peak detection: strictly local maxima at or above C1 (1e-6 W/m²).
	for i := len(samples) - 2; i > 0; i-- {
		cur := samples[i].flux
		if cur > samples[i-1].flux && cur > samples[i+1].flux && cur >= 1e-6 {
			at := parseSpaceTime(samples[i].t)
			label := flareClassText(cur)
			data.Flares = append(data.Flares, fmt.Sprintf("%s · %s UTC", label, at.Format("15:04 02.01")))
			if data.FlareLastClass == nil {
				lastLabel := label
				lastTime := at.Format("15:04 (02.01)")
				data.FlareLastClass = &lastLabel
				data.FlareLastTime = &lastTime
			}
		}
	}
	data.FlaresKnown = true
	step := 1
	if len(samples) > 60 {
		step = len(samples) / 60
	}
	for i := 0; i < len(samples); i += step {
		data.XRaySeries = append(data.XRaySeries, SeriesPoint{T: samples[i].t, V: math.Log10(samples[i].flux)})
	}
	return data, nil
}

// parseProtons reads the GOES integral proton product and keeps the ≥10 MeV band.
func parseProtons(body []byte) (SpaceSourceData, error) {
	var rows []struct {
		TimeTag string   `json:"time_tag"`
		Flux    *float64 `json:"flux"`
		Energy  string   `json:"energy"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return SpaceSourceData{}, errors.New("Protonen-JSON ungültig")
	}
	type sample struct {
		t    string
		flux float64
	}
	var samples []sample
	for _, row := range rows {
		if !strings.Contains(strings.TrimSpace(row.Energy), "10 MeV") {
			continue
		}
		if row.Flux == nil || math.IsNaN(*row.Flux) || *row.Flux < 0 {
			continue
		}
		samples = append(samples, sample{t: row.TimeTag, flux: *row.Flux})
	}
	if len(samples) == 0 {
		return SpaceSourceData{}, errors.New("kein ≥10 MeV Protonenkanal enthalten")
	}
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].t < samples[j].t })
	latest := samples[len(samples)-1]
	data := SpaceSourceData{ProtonFlux: sp(latest.flux), UpdatedAt: latest.t}
	step := 1
	if len(samples) > 48 {
		step = len(samples) / 48
	}
	for i := 0; i < len(samples); i += step {
		data.ProtonSeries = append(data.ProtonSeries, SeriesPoint{T: samples[i].t, V: samples[i].flux})
	}
	return data, nil
}

// parseSSN reads the SWPC observed solar-cycle indices (monthly rows).
func parseSSN(body []byte) (SpaceSourceData, error) {
	var rows []map[string]interface{}
	if err := json.Unmarshal(body, &rows); err != nil {
		return SpaceSourceData{}, errors.New("Sonnenflecken-JSON ungültig")
	}
	type sample struct {
		tag string
		ssn float64
	}
	var samples []sample
	for _, row := range rows {
		tag := firstString(row, "time-tag", "time_tag", "time")
		if tag == "" {
			continue
		}
		value, ok := firstFiniteRange(row, 0, 1000, "ssn", "observed_swpc_ssn")
		if !ok {
			continue
		}
		samples = append(samples, sample{tag: tag, ssn: value})
	}
	if len(samples) == 0 {
		return SpaceSourceData{}, errors.New("keine gültige Sonnenfleckenzahl")
	}
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].tag < samples[j].tag })
	latest := samples[len(samples)-1]
	count := int(math.Round(latest.ssn))
	updatedAt := latest.tag
	if len(updatedAt) == 7 {
		updatedAt += "-01"
	}
	return SpaceSourceData{Sunspot: sp(count), UpdatedAt: updatedAt}, nil
}

// parseDst reads the SWPC Kyoto Dst product (verified: array of objects).
func parseDst(body []byte) (SpaceSourceData, error) {
	var rows []struct {
		TimeTag string   `json:"time_tag"`
		Dst     *float64 `json:"dst"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return SpaceSourceData{}, errors.New("Dst-JSON ungültig")
	}
	data := SpaceSourceData{}
	bestTag := ""
	var best *float64
	for _, row := range rows {
		value := validMeasured(row.Dst, -1000, 1000)
		if value == nil {
			continue
		}
		data.DstSeries = append(data.DstSeries, SeriesPoint{T: row.TimeTag, V: *value})
		if row.TimeTag >= bestTag {
			bestTag = row.TimeTag
			best = value
		}
	}
	if len(data.DstSeries) == 0 {
		return SpaceSourceData{}, errors.New("keine gültigen Dst-Werte")
	}
	data.DstSeries = sortedSeries(data.DstSeries)
	data.Dst = best
	data.UpdatedAt = bestTag
	return data, nil
}

// parseOvation reads the OVATION hemispheric power tabular text. Verified columns:
// observation time, forecast time, north power, south power (gigawatts).
func parseOvation(body []byte) (SpaceSourceData, error) {
	data := SpaceSourceData{}
	bestTag := ""
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		north, northErr := strconv.ParseFloat(fields[2], 64)
		south, southErr := strconv.ParseFloat(fields[3], 64)
		if northErr != nil || southErr != nil || north < 0 || south < 0 || north > 1000 || south > 1000 {
			continue
		}
		if fields[0] < bestTag {
			continue
		}
		bestTag = fields[0]
		data.AuroraNorth = sp(north)
		data.AuroraSouth = sp(south)
	}
	if data.AuroraNorth == nil {
		return SpaceSourceData{}, errors.New("keine gültigen Hemispheric-Power-Zeilen")
	}
	data.UpdatedAt = strings.Replace(strings.Replace(bestTag, "_", "T", 1), " ", "T", 1) + ":00Z"
	return data, nil
}

// parseSpaceTime parses the timestamps SWPC returns and never fabricates "now".
func parseSpaceTime(raw string) time.Time {
	layouts := []string{
		time.RFC3339,
		"2006-01-02T15:04:05Z",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02_15:04",
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed.UTC()
		}
	}
	return time.Time{}
}
