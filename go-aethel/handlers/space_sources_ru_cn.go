// STATUS: DIAMANT VGT SUPREME
// Verified RU and CN space weather adapters.
//
// Both wire formats were captured from the live public endpoints on 2026-11-30
// and are stored trimmed under handlers/testdata/space/. A parser rejects a
// payload it cannot fully attribute instead of filling a field with a guess.
//
// RU — IKI RAS (Space Research Institute, Moscow) one-hour auroral-oval forecast:
// https://spaceweather.ru/forecast/data/Auroral_oval_boundaries.txt
// The public mirror rsyncs this file from www.iki.rssi.ru (its public sw-sync
// script names the origin); the IKI origin host itself does not answer HTTPS
// from this environment, the HTTPS mirror does. The product publishes the
// poleward and equatorward auroral-oval boundaries for the next hour as
// geomagnetic latitude per magnetic local time (24 values), the current AL
// estimate and the product update time in UT. Aethel normalises only the
// equatorward boundary: its minimum is the lowest geomagnetic latitude with
// auroral precipitation, which is exactly the dashboard's aurora_min_lat field.
//
// CN — National Center for Space Weather (NCSW), National Satellite
// Meteorological Center / CMA, daily report product:
// https://img.nsmc.org.cn/PORTAL/NCSW/PRODUCT//SEVP_NSMC_SWFC_NCSW_ESWE_AGLB_LNO_P9_YYYYMMDDHHmm07200.XML
// The endpoint is referenced by the NCSW website's own JavaScript
// (www.nsmc.org.cn/nsmc/spaceweather/js/module.sws.xmldata.js) and is served
// without authentication. Aethel normalises the T1 forecast probabilities for
// M-class flares, X-class flares and proton events (whole percent values as
// published) plus the report's UTC verification time. No value is converted or
// interpolated.
//
// Deliberately not wired, documented instead of guessed:
//   - SEPC (www.sepc.ac.cn) publishes comparable daily products but only over
//     plain HTTP. The strict adapter URL gate (space_sources.go) allows HTTPS
//     only (HTTP for loopback hosts only), so SEPC cannot be used without
//     weakening that gate.
//   - spacemapper.cn re-publishes SEPC orbit-forecast files, but its file
//     endpoint answers "Please login or use request id" without a personal
//     request id, i.e. it is not public without registration.
//   - IZMIRAN (www.izmiran.ru/services/iweather/graf/) serves verified public
//     solar-wind, 45-day SSN/F10.7 and "kp and ap" files. The kp/ap file has no
//     published column layout, so it is not parsed. The IZMIRAN solar-wind file
//     is reachable but is not wired: NOAA SWPC already owns the solar-wind
//     measurement and a second adapter must not silently override it.
package handlers

import (
	"encoding/xml"
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	// ikiAuroralProductMarker and ikiAuroralInstituteMarker prove that the
	// payload is the documented IKI RAS auroral-oval product and not an
	// arbitrary text/HTML answer from a broken mirror.
	ikiAuroralProductMarker   = "auroral oval boundaries"
	ikiAuroralInstituteMarker = "Space Research Institute RAS"
	ikiAuroralSectionMarker   = "Equatorward boundary of the auroral oval"
	ikiAuroralLatitudePrefix  = "Geomagnetic latitude, degrees:"
	ikiAuroralMLTStations     = 24
	ikiAuroralUpdatedHeading  = "Updated at:"
	// ikiAuroralLatitudeFloor/Cap bound a physically possible geomagnetic
	// latitude; the product uses degrees without a unit suffix per value.
	ikiAuroralLatitudeFloor = -90.0
	ikiAuroralLatitudeCap   = 90.0
)

// parseIKIAuroralOvalBoundaries reads the IKI RAS one-hour auroral-oval forecast
// text product (real capture: testdata/space/iki_auroral_oval_boundaries.txt).
// The normalised value is the minimum equatorward boundary latitude; the
// provenance timestamp is the product's own "Updated at" UT stamp.
func parseIKIAuroralOvalBoundaries(body []byte) (SpaceSourceData, error) {
	text := string(body)
	if !strings.Contains(text, ikiAuroralProductMarker) || !strings.Contains(text, ikiAuroralInstituteMarker) {
		return SpaceSourceData{}, errors.New("kein IKI-RAS-Auroraprodukt (Produktkopf fehlt)")
	}
	lines := strings.Split(text, "\n")
	section := -1
	for index, line := range lines {
		if strings.Contains(line, ikiAuroralSectionMarker) {
			section = index
			break
		}
	}
	if section < 0 {
		return SpaceSourceData{}, errors.New("Äquatorrand-Abschnitt fehlt")
	}
	values, err := ikiAuroralLatitudes(lines[section+1:])
	if err != nil {
		return SpaceSourceData{}, err
	}
	updatedAt, err := ikiAuroralUpdatedAt(lines)
	if err != nil {
		return SpaceSourceData{}, err
	}
	minimum := values[0]
	for _, value := range values[1:] {
		if value < minimum {
			minimum = value
		}
	}
	return SpaceSourceData{AuroraMinLat: sp(minimum), UpdatedAt: updatedAt}, nil
}

// ikiAuroralLatitudes parses the first "Geomagnetic latitude, degrees:" row that
// follows the equatorward-boundary heading. Exactly 24 MLT stations are required;
// a different station count means the product format changed and is rejected.
// Scanning stops at the next "… boundary of …" heading so a missing equatorward
// row can never be silently replaced by the diffuse-aurora row.
func ikiAuroralLatitudes(lines []string) ([]float64, error) {
	for index, line := range lines {
		if index > 6 {
			break // the latitude row directly follows the heading
		}
		trimmed := strings.TrimSpace(line)
		if index > 0 && strings.Contains(trimmed, "boundary of") {
			break // next product section starts
		}
		offset := strings.Index(trimmed, ikiAuroralLatitudePrefix)
		if offset < 0 {
			continue
		}
		fields := strings.Fields(trimmed[offset+len(ikiAuroralLatitudePrefix):])
		if len(fields) != ikiAuroralMLTStations {
			return nil, errors.New("Auroraprodukt enthält nicht 24 MLT-Stützstellen")
		}
		values := make([]float64, 0, len(fields))
		for _, field := range fields {
			value, parseErr := strconv.ParseFloat(field, 64)
			if parseErr != nil || value < ikiAuroralLatitudeFloor || value > ikiAuroralLatitudeCap {
				return nil, errors.New("Auroraprodukt enthält eine ungültige Breite")
			}
			values = append(values, value)
		}
		return values, nil
	}
	return nil, errors.New("Breitengrad-Zeile fehlt")
}

// ikiAuroralUpdatedAt reads the product's own update stamp ("UT  HH:MM,
// DD.MM.YYYY" under "Updated at:"). A missing or unparsable stamp is a parse
// failure: without it the value cannot be attributed in time.
func ikiAuroralUpdatedAt(lines []string) (string, error) {
	heading := -1
	for index, line := range lines {
		if strings.Contains(line, ikiAuroralUpdatedHeading) {
			heading = index
			break
		}
	}
	if heading < 0 {
		return "", errors.New("IKI-Produkt enthält keinen Aktualisierungszeitpunkt")
	}
	for index := heading + 1; index < len(lines) && index <= heading+6; index++ {
		trimmed := strings.TrimSpace(lines[index])
		if !strings.HasPrefix(trimmed, "UT") {
			continue
		}
		stamp := strings.TrimSpace(strings.TrimPrefix(trimmed, "UT"))
		parts := strings.SplitN(stamp, ",", 2)
		if len(parts) != 2 {
			continue
		}
		parsed, parseErr := time.Parse("15:04 02.01.2006", strings.TrimSpace(parts[0])+" "+strings.TrimSpace(parts[1]))
		if parseErr != nil {
			continue
		}
		return parsed.UTC().Format(time.RFC3339), nil
	}
	return "", errors.New("IKI-Zeitstempel nicht auswertbar")
}

// ncswDailyReport is the subset of the NCSW daily report that Aethel consumes.
// Element names are the product's own, including the T1 (next 24 h) suffix.
type ncswDailyReport struct {
	XMLName       xml.Name `xml:"DailyReport"`
	VerifyTimeUTC string   `xml:"VERIFY_TIME_UTC"`
	EditDateUTC   string   `xml:"EDIT_DATE_UTC"`
	FlareM        string   `xml:"SOLAR_FORECAST_CN_YBFX_FLARE_M_24_T1"`
	FlareX        string   `xml:"SOLAR_FORECAST_CN_YBFX_FLARE_X_24_T1"`
	Proton        string   `xml:"GEOMAG_FORECAST_CN_YBFX_PROTON_PR_24_T1"`
}

// parseNCSWDailyReport reads the NCSW/CMA daily report XML (real capture:
// testdata/space/ncsw_daily_report.xml). It normalises the three documented T1
// forecast probabilities and the report's UTC verification time. A probability
// outside 0-100 fails the whole payload; a missing block is reported as absent
// (nil), never as zero.
func parseNCSWDailyReport(body []byte) (SpaceSourceData, error) {
	var report ncswDailyReport
	if err := xml.Unmarshal(body, &report); err != nil {
		return SpaceSourceData{}, errors.New("kein NCSW-DailyReport (XML ungültig)")
	}
	flareM, err := ncswProbability(report.FlareM)
	if err != nil {
		return SpaceSourceData{}, err
	}
	flareX, err := ncswProbability(report.FlareX)
	if err != nil {
		return SpaceSourceData{}, err
	}
	proton, err := ncswProbability(report.Proton)
	if err != nil {
		return SpaceSourceData{}, err
	}
	if flareM == nil && flareX == nil && proton == nil {
		return SpaceSourceData{}, errors.New("NCSW-Bericht enthält keine Wahrscheinlichkeiten")
	}
	updatedAt, err := ncswUpdatedAt(report)
	if err != nil {
		return SpaceSourceData{}, err
	}
	return SpaceSourceData{
		ProbMClass: flareM,
		ProbXClass: flareX,
		ProbProton: proton,
		UpdatedAt:  updatedAt,
	}, nil
}

// ncswProbability parses one published whole-percent probability. An empty
// element means "not published" and stays absent.
func ncswProbability(raw string) (*int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	value, err := strconv.Atoi(trimmed)
	if err != nil {
		return nil, errors.New("NCSW-Wahrscheinlichkeit ist keine ganze Zahl")
	}
	if value < 0 || value > 100 {
		return nil, errors.New("NCSW-Wahrscheinlichkeit außerhalb 0-100")
	}
	return sp(value), nil
}

// ncswUpdatedAt prefers the product's UTC verification time and falls back to
// its UTC edit time. Both are published as wall-clock UTC without zone suffix.
func ncswUpdatedAt(report ncswDailyReport) (string, error) {
	for _, raw := range []string{report.VerifyTimeUTC, report.EditDateUTC} {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", time.RFC3339} {
			if parsed, err := time.Parse(layout, trimmed); err == nil {
				return parsed.UTC().Format(time.RFC3339), nil
			}
		}
	}
	return "", errors.New("NCSW-Bericht enthält keinen auswertbaren UTC-Zeitstempel")
}
