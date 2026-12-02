package geoint

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// HazardsCollector manages live geophysical hazards (USGS earthquakes, FIRMS thermal anomalies)
type HazardsCollector struct {
	client       *http.Client
	bus          *GeoEntityBus
	firmsMapKey  string
	cacheMu      sync.RWMutex
	cachedQuakes []GeoEntity
	cachedFires  []GeoEntity
	lastFetch    time.Time
	cacheTTL     time.Duration
}

// NewHazardsCollector creates a HazardsCollector
func NewHazardsCollector(bus *GeoEntityBus, firmsMapKey string) *HazardsCollector {
	return &HazardsCollector{
		client: &http.Client{
			Timeout: 15 * time.Second,
		},
		bus:         bus,
		firmsMapKey: firmsMapKey,
		cacheTTL:    5 * time.Minute,
	}
}

// Refresh fetches earthquakes and fires and updates the entity bus
func (c *HazardsCollector) Refresh(ctx context.Context) ([]GeoEntity, error) {
	c.cacheMu.RLock()
	if time.Since(c.lastFetch) < c.cacheTTL && (len(c.cachedQuakes) > 0 || len(c.cachedFires) > 0) {
		all := make([]GeoEntity, 0, len(c.cachedQuakes)+len(c.cachedFires))
		all = append(all, c.cachedQuakes...)
		all = append(all, c.cachedFires...)
		c.cacheMu.RUnlock()
		return all, nil
	}
	c.cacheMu.RUnlock()

	quakes, errQuakes := c.fetchUSGSEarthquakes(ctx)
	fires, errFires := c.fetchFIRMSFires(ctx)

	c.cacheMu.Lock()
	if len(quakes) > 0 {
		c.cachedQuakes = quakes
	}
	if len(fires) > 0 {
		c.cachedFires = fires
	}
	c.lastFetch = time.Now().UTC()
	all := make([]GeoEntity, 0, len(c.cachedQuakes)+len(c.cachedFires))
	all = append(all, c.cachedQuakes...)
	all = append(all, c.cachedFires...)
	c.cacheMu.Unlock()

	if len(all) > 0 {
		c.bus.UpsertBatch(all)
	}

	statusMsg := "OK"
	// FIRMS is a separate source from USGS, so its failure must be visible on its own. The
	// caller already had this branch; the callee never returned an error, so it never fired
	// and the panel read "OK" for a source that had answered nothing.
	lastError := ""
	switch {
	case errQuakes != nil && errFires != nil:
		statusMsg = "DEGRADED"
		lastError = fmt.Sprintf("USGS: %v | NASA FIRMS: %v", errQuakes, errFires)
	case errQuakes != nil:
		statusMsg = "DEGRADED"
		lastError = fmt.Sprintf("USGS: %v", errQuakes)
	case errFires != nil:
		statusMsg = "DEGRADED"
		lastError = fmt.Sprintf("NASA FIRMS: %v", errFires)
	}
	if errors.Is(errFires, errFIRMSNotConfigured) && errQuakes == nil {
		// No key at all is not a degraded source, it is an absent one.
		statusMsg = "OFFLINE"
	}

	c.bus.UpdateCollectorStatus("hazards", CollectorStatus{
		Name:         "Hazards (USGS Earthquakes & NASA FIRMS)",
		Enabled:      true,
		ActiveCount:  len(all),
		LastRefresh:  time.Now().UTC(),
		LastError:    lastError,
		SourceStatus: statusMsg,
	})

	return all, nil
}

// FetchUSGSEarthquakes loads real-time M2.5+ earthquake GeoJSON from USGS
func (c *HazardsCollector) fetchUSGSEarthquakes(ctx context.Context) ([]GeoEntity, error) {
	url := "https://earthquake.usgs.gov/earthquakes/feed/v1.0/summary/2.5_day.geojson"
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Aethel-GEOINT/1.0")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("usgs earthquakes returned %d", resp.StatusCode)
	}

	body, err := readBoundedBody(resp.Body, 8*1024*1024)
	if err != nil {
		return nil, err
	}

	var payload struct {
		Features []struct {
			ID         string `json:"id"`
			Properties struct {
				Mag     float64 `json:"mag"`
				Place   string  `json:"place"`
				Time    int64   `json:"time"`
				Updated int64   `json:"updated"`
				Alert   string  `json:"alert"`
				Status  string  `json:"status"`
				Tsunami int     `json:"tsunami"`
				URL     string  `json:"url"`
			} `json:"properties"`
			Geometry struct {
				Coordinates []float64 `json:"coordinates"` // [lon, lat, depth_km]
			} `json:"geometry"`
		} `json:"features"`
	}

	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}

	entities := make([]GeoEntity, 0, len(payload.Features))
	for _, f := range payload.Features {
		if len(f.Geometry.Coordinates) < 2 {
			continue
		}
		lon := f.Geometry.Coordinates[0]
		lat := f.Geometry.Coordinates[1]
		depthKm := 10.0
		if len(f.Geometry.Coordinates) >= 3 {
			depthKm = f.Geometry.Coordinates[2]
		}

		eventTime := time.UnixMilli(f.Properties.Time).UTC()
		label := fmt.Sprintf("M%.1f Earthquake · %s", f.Properties.Mag, f.Properties.Place)

		severity := "MODERATE"
		if f.Properties.Mag >= 6.0 {
			severity = "MAJOR"
		} else if f.Properties.Mag >= 7.0 {
			severity = "CRITICAL"
		}

		entities = append(entities, GeoEntity{
			ID:     "quake:" + f.ID,
			Type:   TypeEarthquake,
			Source: "usgs",
			Label:  label,
			Position: GeoPosition{
				Latitude:  lat,
				Longitude: lon,
				Altitude:  -depthKm * 1000.0, // underground depth in meters
			},
			Timestamp:      eventTime,
			Freshness:      1.0,
			Confidence:     100,
			Classification: severity,
			Metadata: map[string]any{
				"magnitude": f.Properties.Mag,
				"place":     f.Properties.Place,
				"depth_km":  depthKm,
				"alert":     f.Properties.Alert,
				"tsunami":   f.Properties.Tsunami == 1,
				"url":       f.Properties.URL,
			},
		})
	}

	return entities, nil
}

// errFIRMSNotConfigured separates an absent source from a failing one. Without a key there is
// nothing to collect, which is a different statement from a source that answered badly.
var errFIRMSNotConfigured = errors.New("kein NASA-FIRMS-API-Schluessel konfiguriert")

// FetchFIRMSFires fetches live thermal hotspots from NASA FIRMS VIIRS NRT
func (c *HazardsCollector) fetchFIRMSFires(ctx context.Context) ([]GeoEntity, error) {
	if c.firmsMapKey == "" {
		return nil, errFIRMSNotConfigured
	}

	url := fmt.Sprintf("https://firms.modaps.eosdis.nasa.gov/api/country/csv/%s/VIIRS_NOAA20_NRT/WORLD/1", c.firmsMapKey)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("FIRMS-Anfrage aufbauen: %w", err)
	}
	req.Header.Set("User-Agent", "Aethel-GEOINT/1.0")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("FIRMS nicht erreichbar: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("FIRMS antwortete mit HTTP %d", resp.StatusCode)
	}
	defer resp.Body.Close()

	body, err := readBoundedBody(resp.Body, 8*1024*1024)
	if err != nil {
		return nil, fmt.Errorf("FIRMS-Antwort lesen: %w", err)
	}

	lines := strings.Split(string(body), "\n")
	if len(lines) < 2 {
		return nil, errors.New("FIRMS-Antwort enthielt keine Datensätze")
	}

	entities := make([]GeoEntity, 0)
	now := time.Now().UTC()
	skipped := 0

	for i, line := range lines {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, ",")
		// Twelve columns are read below, up to parts[11]. The guard used to sit at eight,
		// so a response with eight to eleven columns panicked on parts[11] and took the
		// collector down with it. The bound now matches what the loop actually touches.
		if len(parts) < 12 {
			skipped++
			continue
		}

		var lat, lon, brightness, frp float64
		// The parse errors are checked. A row whose latitude is not numeric leaves lat at
		// zero, and the entity would then be placed at 0,0 — a fire reported in the Gulf of
		// Guinea, produced from a source that said nothing of the kind.
		if _, err := fmt.Sscanf(parts[1], "%f", &lat); err != nil {
			skipped++
			continue
		}
		if _, err := fmt.Sscanf(parts[2], "%f", &lon); err != nil {
			skipped++
			continue
		}
		if lat == 0 && lon == 0 {
			skipped++
			continue
		}
		// Brightness and FRP are informative but not positional; a missing one is recorded
		// as zero rather than being grounds to drop the observation.
		fmt.Sscanf(parts[3], "%f", &brightness)
		fmt.Sscanf(parts[11], "%f", &frp)

		confidence := strings.TrimSpace(parts[8])
		daynight := strings.TrimSpace(parts[9])

		// FIRMS states its own confidence per detection; the code asserted a flat 90 for
		// every hotspot regardless of what the source said.
		confidenceScore := 90
		switch strings.ToLower(confidence) {
		case "h":
			confidenceScore = 95
		case "n":
			confidenceScore = 80
		case "l":
			confidenceScore = 60
		}

		id := fmt.Sprintf("fire:firms-%d", i)
		entities = append(entities, GeoEntity{
			ID:     id,
			Type:   TypeFire,
			Source: "nasa_firms",
			Label:  fmt.Sprintf("Thermal Anomaly (FRP: %.1f MW)", frp),
			Position: GeoPosition{
				Latitude:  lat,
				Longitude: lon,
			},
			Timestamp:      now,
			Freshness:      1.0,
			Confidence:     confidenceScore,
			Classification: "THERMAL_HOTSPOT",
			Metadata: map[string]any{
				"brightness_k": brightness,
				"frp_mw":       frp,
				"confidence":   confidence,
				"daynight":     daynight,
			},
		})
		if len(entities) >= 500 {
			break
		}
	}

	// A response that parsed to nothing is a broken source, not an empty world. Returning
	// success here meant an HTML error page served with status 200 produced "OK" and zero
	// fires, which reads identically to a day with no thermal activity.
	if len(entities) == 0 {
		return nil, fmt.Errorf("FIRMS-Antwort enthielt keine auswertbaren Datensaetze (%d uebersprungen)", skipped)
	}

	return entities, nil
}
