// STATUS: DIAMANT VGT SUPREME
// Space weather snapshot assembly — bounded parallel fetch, honest availability,
// per-source timestamps and a stale-capable cache.
package handlers

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"go-aethel/security"
)

// spaceSnapshotTTL is the freshness window for a fully assembled snapshot.
const spaceSnapshotTTL = 45 * time.Second

// spaceBuildOptions are injectable for tests; production relies on the defaults.
type spaceBuildOptions struct {
	Client       *http.Client
	URLOverrides map[string]string
	RetryFailed  bool
	Now          time.Time
	Timeout      time.Duration
}

type spaceCacheSource struct {
	Status        SpaceSourceStatus
	Data          SpaceSourceData
	HasData       bool
	DataFetchedAt time.Time
}

type spaceSnapshotCache struct {
	mu          sync.Mutex
	sources     map[string]spaceCacheSource
	assembledAt time.Time
	last        SpaceWeatherResponse
}

var spaceSnapshotStore = &spaceSnapshotCache{sources: map[string]spaceCacheSource{}}

// resetSpaceSnapshotCache clears the process cache. Tests use it for isolation;
// the handler never needs it.
func resetSpaceSnapshotCache() {
	spaceSnapshotStore.mu.Lock()
	defer spaceSnapshotStore.mu.Unlock()
	spaceSnapshotStore.sources = map[string]spaceCacheSource{}
	spaceSnapshotStore.assembledAt = time.Time{}
	spaceSnapshotStore.last = SpaceWeatherResponse{}
}

// spaceSnapshotBuilder is the handler's fetch seam so tests can run without network.
var spaceSnapshotBuilder = buildSpaceWeatherSnapshot

func cachedSnapshotFresh(now time.Time) (SpaceWeatherResponse, bool) {
	spaceSnapshotStore.mu.Lock()
	defer spaceSnapshotStore.mu.Unlock()
	if spaceSnapshotStore.assembledAt.IsZero() || now.Sub(spaceSnapshotStore.assembledAt) > spaceSnapshotTTL {
		return SpaceWeatherResponse{}, false
	}
	return spaceSnapshotStore.last, true
}

func storeSnapshot(resp SpaceWeatherResponse, now time.Time) {
	spaceSnapshotStore.mu.Lock()
	defer spaceSnapshotStore.mu.Unlock()
	spaceSnapshotStore.last = resp
	spaceSnapshotStore.assembledAt = now
}

// snapshotHasCachedResult reports whether a previous assembly (or any cached
// measurement) exists, which is the precondition for retry=failed.
func snapshotHasCachedResult() bool {
	spaceSnapshotStore.mu.Lock()
	defer spaceSnapshotStore.mu.Unlock()
	if spaceSnapshotStore.last.SnapshotState != "" {
		return true
	}
	for _, entry := range spaceSnapshotStore.sources {
		if entry.HasData {
			return true
		}
	}
	return false
}

// buildSpaceWeatherSnapshot fetches every selected source in parallel and returns a
// partial snapshot as soon as each source settled. It never blocks longer than one
// source timeout (all fetches share the same 3 s budget).
func buildSpaceWeatherSnapshot(ctx context.Context, opts spaceBuildOptions) SpaceWeatherResponse {
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if opts.Timeout <= 0 {
		opts.Timeout = spaceSourceTimeout
	}
	client := opts.Client
	if client == nil {
		client = newSpaceSourceClient()
	}

	spaceSnapshotStore.mu.Lock()
	retryFailed := opts.RetryFailed
	if retryFailed && len(spaceSnapshotStore.sources) == 0 {
		retryFailed = false // nothing cached yet: a retry request becomes a full fetch
	}
	spaceSnapshotStore.mu.Unlock()

	selected := make([]spaceSourceSpec, 0, len(spaceSourceCatalog))
	for _, spec := range spaceSourceCatalog {
		if retryFailed {
			spaceSnapshotStore.mu.Lock()
			entry, known := spaceSnapshotStore.sources[spec.ID]
			spaceSnapshotStore.mu.Unlock()
			if !known || entry.Status.State == SpaceSourceOK || entry.Status.State == SpaceSourceNotConfigured {
				continue
			}
		}
		selected = append(selected, spec)
	}

	outcomes := fetchSpaceSourcesParallel(ctx, client, selected, opts.URLOverrides, opts.Timeout, now)

	spaceSnapshotStore.mu.Lock()
	for _, outcome := range outcomes {
		applyOutcomeToCache(outcome, now)
	}
	snapshot := assembleSnapshotLocked(now)
	spaceSnapshotStore.mu.Unlock()
	return snapshot
}

// applyOutcomeToCache merges one fetch outcome, reusing an earlier measurement when
// the upstream is currently unreachable. Reused measurements are marked stale when
// they are older than spaceStaleAfter and always carry their original timestamp.
func applyOutcomeToCache(outcome spaceSourceOutcome, now time.Time) {
	previous := spaceSnapshotStore.sources[outcome.Status.ID]
	if outcome.Status.State == SpaceSourceOK && outcome.HasData {
		spaceSnapshotStore.sources[outcome.Status.ID] = spaceCacheSource{
			Status:        outcome.Status,
			Data:          outcome.Data,
			HasData:       true,
			DataFetchedAt: now,
		}
		return
	}
	if outcome.Status.State == SpaceSourceNotConfigured || !previous.HasData {
		spaceSnapshotStore.sources[outcome.Status.ID] = spaceCacheSource{Status: outcome.Status}
		return
	}
	age := now.Sub(previous.DataFetchedAt)
	if age > spaceCacheRetention {
		spaceSnapshotStore.sources[outcome.Status.ID] = spaceCacheSource{Status: outcome.Status}
		return
	}
	status := outcome.Status
	status.UsingCached = true
	status.Stale = age > spaceStaleAfter
	status.UpdatedAt = previous.Status.UpdatedAt
	status.Detail = strings.TrimSpace(status.Detail + " — letzte Messung wird unverändert weiter verwendet")
	spaceSnapshotStore.sources[outcome.Status.ID] = spaceCacheSource{
		Status:        status,
		Data:          previous.Data,
		HasData:       true,
		DataFetchedAt: previous.DataFetchedAt,
	}
}

// assembleSnapshotLocked builds the response from the cache. Callers hold the lock.
func assembleSnapshotLocked(now time.Time) SpaceWeatherResponse {
	resp := SpaceWeatherResponse{
		Timestamp:     now.Format(time.RFC3339),
		GeneratedAt:   now.Format(time.RFC3339),
		Cache:         SpaceCacheMiss,
		Sources:       make(map[string]SpaceSourceStatus, len(spaceSourceCatalog)),
		FailedSources: []string{},
	}

	usable := 0
	fresh := 0
	failed := 0
	staleUsable := 0
	for _, spec := range spaceSourceCatalog {
		entry, known := spaceSnapshotStore.sources[spec.ID]
		status := entry.Status
		if !known {
			status = SpaceSourceStatus{
				ID:         spec.ID,
				Label:      spec.Label,
				Provider:   spec.Provider,
				Role:       spec.Role,
				State:      SpaceSourceNotConfigured,
				Configured: spec.Role != "adapter",
				Detail:     "Quelle wurde in diesem Zyklus nicht abgefragt",
			}
		}
		status.Configured = status.Configured || spec.Role != "adapter"
		age := now.Sub(entry.DataFetchedAt)
		if entry.HasData && age > spaceStaleAfter {
			status.Stale = true
		}
		if entry.HasData {
			usable++
			if !status.Stale {
				fresh++
			}
		}
		if status.UsingCached && status.Stale {
			status.Detail = strings.TrimSpace(status.Detail + " (Daten älter als 20 Minuten)")
		}
		resp.Sources[spec.ID] = status
		switch status.State {
		case SpaceSourceTimeout, SpaceSourceUnreachable, SpaceSourceInvalid:
			failed++
			resp.FailedSources = append(resp.FailedSources, spec.ID)
		}
		if entry.HasData && status.Stale {
			staleUsable++
		}
		if entry.HasData {
			applySourceData(&resp, spec.ID, entry.Data)
		}
	}

	kpSource := chooseKpSourceLocked()
	if kpSource != "" {
		entry := spaceSnapshotStore.sources[kpSource]
		resp.KpIndex = entry.Data.Kp
		resp.KpSource = kpSource
		resp.SeriesKp = entry.Data.KpSeries
		if entry.Data.Kp != nil {
			applyKpDerived(&resp, *entry.Data.Kp)
		}
	}

	switch {
	case usable == 0:
		resp.SnapshotState = SpaceSnapshotUnavailable
	case failed > 0:
		resp.SnapshotState = SpaceSnapshotPartial
	case fresh > 0:
		resp.SnapshotState = SpaceSnapshotOK
	default:
		resp.SnapshotState = SpaceSnapshotPartial
	}
	if usable > 0 && staleUsable == usable {
		resp.Stale = true
	}
	resp.Partial = resp.SnapshotState != SpaceSnapshotOK
	registerSpaceFields(&resp)
	return resp
}

// chooseKpSourceLocked prefers a fresh primary source, then a fresh fallback, then
// cached data. The winner determines the Kp value and its provenance.
func chooseKpSourceLocked() string {
	preference := []string{"noaa_kp", "gfz_kp"}
	for _, id := range preference {
		entry, ok := spaceSnapshotStore.sources[id]
		if ok && entry.HasData && entry.Data.Kp != nil && entry.Status.State == SpaceSourceOK && !entry.Status.Stale {
			return id
		}
	}
	for _, id := range preference {
		entry, ok := spaceSnapshotStore.sources[id]
		if ok && entry.HasData && entry.Data.Kp != nil {
			return id
		}
	}
	return ""
}

// fetchSpaceSourcesParallel runs one goroutine per source, each bounded by the same
// per-source timeout. Goroutines are joined before the snapshot is assembled.
func fetchSpaceSourcesParallel(ctx context.Context, client *http.Client, specs []spaceSourceSpec, overrides map[string]string, timeout time.Duration, now time.Time) []spaceSourceOutcome {
	results := make(chan spaceSourceOutcome, len(specs))
	var wg sync.WaitGroup
	for _, spec := range specs {
		spec := spec
		sourceURL, configDetail, configured := spaceSourceURL(spec, overrides)
		if !configured {
			results <- spaceSourceOutcome{Status: SpaceSourceStatus{
				ID:         spec.ID,
				Label:      spec.Label,
				Provider:   spec.Provider,
				Role:       spec.Role,
				State:      SpaceSourceNotConfigured,
				Configured: false,
				Detail:     configDetail,
				FetchedAt:  now.Format(time.RFC3339),
			}}
			continue
		}
		wg.Add(1)
		go func(spec spaceSourceSpec, sourceURL string) {
			defer wg.Done()
			// One supervised worker per source: a panic is contained, the worker
			// still terminates wg.Done via the deferred call and the fan-in
			// assembles the remaining sources.
			security.ProtectBackgroundTask("space.telemetry."+spec.ID, func() {
				sourceCtx, cancel := context.WithTimeout(ctx, timeout)
				defer cancel()
				results <- guardSpaceSourceFetch(sourceCtx, client, spec, sourceURL, now)
			})
		}(spec, sourceURL)
	}
	wg.Wait()
	close(results)
	outcomes := make([]spaceSourceOutcome, 0, len(specs))
	for outcome := range results {
		outcomes = append(outcomes, outcome)
	}
	sort.SliceStable(outcomes, func(i, j int) bool { return outcomes[i].Status.ID < outcomes[j].Status.ID })
	return outcomes
}

// guardSpaceSourceFetch contains a parser panic so the fan-in can never deadlock.
func guardSpaceSourceFetch(ctx context.Context, client *http.Client, spec spaceSourceSpec, sourceURL string, now time.Time) (outcome spaceSourceOutcome) {
	defer func() {
		if recovered := recover(); recovered != nil {
			outcome = spaceSourceOutcome{Status: SpaceSourceStatus{
				ID:         spec.ID,
				Label:      spec.Label,
				Provider:   spec.Provider,
				Role:       spec.Role,
				State:      SpaceSourceInvalid,
				Configured: true,
				Detail:     "Antwortverarbeitung ist abgebrochen (Parser-Fehler)",
				FetchedAt:  time.Now().UTC().Format(time.RFC3339),
			}}
		}
	}()
	return fetchSpaceSource(ctx, spec, sourceURL, client, now)
}

// applySourceData copies a source payload into the snapshot. The RU adapter fills
// the auroral minimum latitude (a field no other source owns); the CN adapter fills
// the forecast probabilities. No adapter overrides a NOAA measurement.
func applySourceData(resp *SpaceWeatherResponse, sourceID string, data SpaceSourceData) {
	switch sourceID {
	case "noaa_plasma":
		resp.SolarWindSpeed = data.WindSpeed
		resp.SolarWindDensity = data.WindDensity
		resp.SeriesWind = data.WindSeries
	case "noaa_mag":
		resp.BtTotal = data.Bt
		resp.BzVector = data.Bz
		resp.SeriesMagBz = data.MagSeries
	case "noaa_xray":
		resp.SolarXRayFlux = data.XRayClass
		resp.XRayFlux = data.XRayFlux
		resp.FlareMax72h = data.FlareMaxClass
		resp.FlareLastClass = data.FlareLastClass
		resp.FlareLastTime = data.FlareLastTime
		if data.FlaresKnown {
			resp.RecentFlares = data.Flares
		}
		resp.SeriesXRay = data.XRaySeries
		if data.XRayFlux != nil {
			resp.RScale = sp(rScaleFromFlux(*data.XRayFlux))
		}
	case "noaa_proton":
		resp.ProtonFlux10MeV = data.ProtonFlux
		resp.SeriesProton = data.ProtonSeries
		if data.ProtonFlux != nil {
			resp.SScale = sp(sScaleFromProton(*data.ProtonFlux))
		}
	case "noaa_ssn":
		resp.SunspotCount = data.Sunspot
	case "noaa_dst":
		resp.DstIndex = data.Dst
		resp.SeriesDst = data.DstSeries
		if data.Dst != nil {
			resp.DstStatus = sp(dstStatus(*data.Dst))
		}
	case "noaa_ovation":
		resp.AuroraNorthPower = data.AuroraNorth
		resp.AuroraSouthPower = data.AuroraSouth
		if data.AuroraNorth != nil && data.AuroraSouth != nil {
			resp.AuroraHemispheric = sp((*data.AuroraNorth + *data.AuroraSouth) / 2)
		}
	case "noaa_kp", "gfz_kp":
		// Kp is applied once, from the preferred source (see chooseKpSourceLocked).
	case "ru_space_weather":
		// Geomagnetic latitude of the equatorward auroral-oval boundary. The
		// dashboard field is textual, so the unit is part of the value.
		if data.AuroraMinLat != nil {
			resp.AuroraMinLat = sp(fmt.Sprintf("%.0f° geomagn.", *data.AuroraMinLat))
		}
	case "cn_space_weather":
		resp.ProbMClass = data.ProbMClass
		resp.ProbXClass = data.ProbXClass
		resp.ProbProton = data.ProbProton
	}
}

// registerSpaceFields publishes the per-field provenance map. A field is ok only when
// its source delivered a value in this snapshot (possibly cached and marked stale).
func registerSpaceFields(resp *SpaceWeatherResponse) {
	resp.Fields = make(map[string]SpaceFieldState, 30)
	register := func(field, source string, available, derived bool, detail string) {
		state := SpaceSourceNotConfigured
		updatedAt := ""
		stale := false
		if source == "" {
			resp.Fields[field] = SpaceFieldState{State: SpaceSourceNotConfigured, Detail: detail}
			return
		}
		if status, ok := resp.Sources[source]; ok {
			state = status.State
			updatedAt = status.UpdatedAt
			stale = status.Stale
		}
		if available {
			state = SpaceSourceOK
		}
		resp.Fields[field] = SpaceFieldState{
			Source:    source,
			State:     state,
			UpdatedAt: updatedAt,
			Stale:     available && stale,
			Derived:   derived,
			Detail:    detail,
		}
	}

	kpSource := resp.KpSource
	register("kp_index", kpSource, resp.KpIndex != nil, false, "")
	register("kp_status", kpSource, resp.KpStatus != nil, true, "abgeleitet aus dem gemessenen Kp")
	register("g_scale", kpSource, resp.GScale != nil, true, "abgeleitet aus dem gemessenen Kp (NOAA-G-Schwellen)")
	register("geomagnetic_field_status", kpSource, resp.GeomagneticField != nil, true, "abgeleitet aus dem gemessenen Kp")
	register("aurora_activity_level", kpSource, resp.AuroraActivity != nil, true, "abgeleitet aus dem gemessenen Kp")
	register("geo_forecast", kpSource, resp.GeoForecast != nil, true, "abgeleitet aus dem aktuellen Kp — keine NOAA-Prognose")
	register("solar_wind_speed_km_s", "noaa_plasma", resp.SolarWindSpeed != nil, false, "")
	register("solar_wind_density_p_cm3", "noaa_plasma", resp.SolarWindDensity != nil, false, "")
	register("bt_total_nt", "noaa_mag", resp.BtTotal != nil, false, "")
	register("bz_vector_nt", "noaa_mag", resp.BzVector != nil, false, "")
	register("solar_xray_flux_class", "noaa_xray", resp.SolarXRayFlux != nil, true, "Klasse aus gemessenem GOES-Fluss")
	register("xray_flux", "noaa_xray", resp.XRayFlux != nil, false, "")
	register("r_scale", "noaa_xray", resp.RScale != nil, true, "abgeleitet aus dem gemessenen Röntgenfluss (NOAA-R-Schwellen)")
	register("flare_max_72h", "noaa_xray", resp.FlareMax72h != nil, false, "")
	register("flare_last_class", "noaa_xray", resp.FlareLastClass != nil, false, "")
	register("flare_last_time", "noaa_xray", resp.FlareLastTime != nil, false, "")
	register("proton_flux_10mev", "noaa_proton", resp.ProtonFlux10MeV != nil, false, "")
	register("s_scale", "noaa_proton", resp.SScale != nil, true, "abgeleitet aus dem gemessenen Protonenfluss (NOAA-S-Schwellen)")
	register("sunspot_count", "noaa_ssn", resp.SunspotCount != nil, false, "")
	register("dst_index_nt", "noaa_dst", resp.DstIndex != nil, false, "")
	register("dst_status", "noaa_dst", resp.DstStatus != nil, true, "abgeleitet aus dem gemessenen Dst")
	register("aurora_hemispheric_power_gw", "noaa_ovation", resp.AuroraHemispheric != nil, false, "")
	register("aurora_north_power_gw", "noaa_ovation", resp.AuroraNorthPower != nil, false, "")
	register("aurora_south_power_gw", "noaa_ovation", resp.AuroraSouthPower != nil, false, "")

	// RU/CN adapters fill fields no NOAA/GFZ source provides. Their state follows
	// the source state; a missing value stays explicit null, never a zero/default.
	register("aurora_min_lat", "ru_space_weather", resp.AuroraMinLat != nil, true, "Minimum des prognostizierten Äquatorrandes der IKI-RAS-Auroraprogonse (geomagnetische Breite)")
	register("prob_m_class", "cn_space_weather", resp.ProbMClass != nil, false, "NCSW/CMA-Tagesprognose, T1 = nächste 24 h")
	register("prob_x_class", "cn_space_weather", resp.ProbXClass != nil, false, "NCSW/CMA-Tagesprognose, T1 = nächste 24 h")
	register("prob_proton", "cn_space_weather", resp.ProbProton != nil, false, "NCSW/CMA-Tagesprognose, T1 = nächste 24 h")

	// Fields without any verified upstream: explicit no-data, never a plausible number.
	resp.Fields["aurora_confidence"] = SpaceFieldState{State: SpaceSourceNotConfigured, Detail: "keine verifizierte Konfidenzquelle"}
}
