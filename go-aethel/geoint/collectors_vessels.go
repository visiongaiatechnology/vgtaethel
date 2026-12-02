package geoint

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// VesselCollector manages maritime AIS vessel tracking
type VesselCollector struct {
	client            *http.Client
	bus               *GeoEntityBus
	cacheMu           sync.RWMutex
	cachedVessels     map[string]GeoEntity
	lastFetch         time.Time
	cacheTTL          time.Duration
	publicFeedEnabled bool
}

// NewVesselCollector creates a new VesselCollector
func NewVesselCollector(bus *GeoEntityBus) *VesselCollector {
	return &VesselCollector{
		client: &http.Client{
			Timeout: 15 * time.Second,
		},
		bus:           bus,
		cachedVessels: make(map[string]GeoEntity),
		cacheTTL:      60 * time.Second,
	}
}

// SetPublicAISFeedEnabled toggles live public AIS polling (Digitraffic Marine AIS GeoJSON).
// Left disabled by default on standalone collector construction so hermetic unit tests without
// an external feed remain deterministic and never invent ships.
func (c *VesselCollector) SetPublicAISFeedEnabled(enabled bool) {
	c.cacheMu.Lock()
	c.publicFeedEnabled = enabled
	c.cacheMu.Unlock()
}

// IngestAISMessage allows live streaming envelopes (WebSocket or webhook) to feed directly into the collector
func (c *VesselCollector) IngestAISMessage(rawJSON []byte) error {
	var env struct {
		MessageType string `json:"MessageType"`
		MetaData    struct {
			MMSI      int     `json:"MMSI"`
			ShipName  string  `json:"ShipName"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
			TimeUTC   string  `json:"time_utc"`
		} `json:"MetaData"`
		Message struct {
			PositionReport struct {
				Cog         float64 `json:"Cog"`
				Sog         float64 `json:"Sog"`
				TrueHeading int     `json:"TrueHeading"`
				NavStatus   int     `json:"NavigationalStatus"`
			} `json:"PositionReport"`
			ShipStaticData struct {
				ImoNumber   int    `json:"ImoNumber"`
				CallSign    string `json:"CallSign"`
				Name        string `json:"Name"`
				Type        int    `json:"Type"`
				Destination string `json:"Destination"`
				Eta         any    `json:"Eta"`
			} `json:"ShipStaticData"`
		} `json:"Message"`
	}

	if err := json.Unmarshal(rawJSON, &env); err != nil {
		return err
	}

	mmsi := fmt.Sprintf("%d", env.MetaData.MMSI)
	if mmsi == "0" || (env.MetaData.Latitude == 0 && env.MetaData.Longitude == 0) {
		return nil
	}

	name := strings.TrimSpace(env.MetaData.ShipName)
	if name == "" {
		name = strings.TrimSpace(env.Message.ShipStaticData.Name)
	}
	if name == "" {
		name = "VESSEL-" + mmsi
	}

	sog := env.Message.PositionReport.Sog
	cog := env.Message.PositionReport.Cog
	heading := float64(env.Message.PositionReport.TrueHeading)
	if heading == 511 {
		heading = cog
	}

	shipType := classifyAISType(env.Message.ShipStaticData.Type)

	entity := GeoEntity{
		ID:     "vessel:" + mmsi,
		Type:   TypeVessel,
		Source: "ais",
		Label:  name,
		Position: GeoPosition{
			Latitude:  env.MetaData.Latitude,
			Longitude: env.MetaData.Longitude,
			Heading:   heading,
			Velocity:  sog * 0.514444, // knots to m/s
			Course:    cog,
		},
		Timestamp:      time.Now().UTC(),
		Freshness:      1.0,
		Confidence:     95,
		Classification: shipType,
		Metadata: map[string]any{
			"mmsi":        mmsi,
			"imo":         env.Message.ShipStaticData.ImoNumber,
			"callsign":    env.Message.ShipStaticData.CallSign,
			"type_code":   env.Message.ShipStaticData.Type,
			"ship_type":   shipType,
			"destination": env.Message.ShipStaticData.Destination,
			"speed_knots": sog,
			"course_deg":  cog,
			"nav_status":  decodeNavStatus(env.Message.PositionReport.NavStatus),
		},
	}

	c.cacheMu.Lock()
	c.cachedVessels[mmsi] = entity
	c.cacheMu.Unlock()

	c.bus.Upsert(entity)
	return nil
}

// Refresh performs periodic snapshot sync
func (c *VesselCollector) Refresh(ctx context.Context) ([]GeoEntity, error) {
	c.cacheMu.RLock()
	publicEnabled := c.publicFeedEnabled
	if len(c.cachedVessels) > 0 && time.Since(c.lastFetch) < c.cacheTTL {
		result := make([]GeoEntity, 0, len(c.cachedVessels))
		for _, v := range c.cachedVessels {
			result = append(result, v)
		}
		c.cacheMu.RUnlock()
		return result, nil
	}
	c.cacheMu.RUnlock()

	if publicEnabled {
		live, err := c.fetchDigitrafficAIS(ctx)
		if err == nil && len(live) > 0 {
			c.cacheMu.Lock()
			for _, v := range live {
				mmsi, _ := v.Metadata["mmsi"].(string)
				if mmsi != "" {
					c.cachedVessels[mmsi] = v
				}
			}
			c.lastFetch = time.Now().UTC()
			c.cacheMu.Unlock()

			c.bus.UpsertBatch(live)
			c.bus.UpdateCollectorStatus("vessels", CollectorStatus{
				Name:         "Maritime AIS (Digitraffic)",
				Enabled:      true,
				ActiveCount:  len(live),
				LastRefresh:  time.Now().UTC(),
				SourceStatus: "OK",
			})
			return live, nil
		}

		c.cacheMu.RLock()
		cached := make([]GeoEntity, 0, len(c.cachedVessels))
		for _, v := range c.cachedVessels {
			cached = append(cached, v)
		}
		c.cacheMu.RUnlock()

		errMsg := "AIS-Feed nicht erreichbar"
		if err != nil {
			errMsg = err.Error()
		}
		c.bus.UpdateCollectorStatus("vessels", CollectorStatus{
			Name:         "Maritime AIS (Digitraffic)",
			Enabled:      true,
			ActiveCount:  len(cached),
			LastRefresh:  time.Now().UTC(),
			LastError:    errMsg,
			SourceStatus: "DEGRADED",
		})
		return cached, nil
	}

	c.cacheMu.RLock()
	cached := make([]GeoEntity, 0, len(c.cachedVessels))
	for _, v := range c.cachedVessels {
		cached = append(cached, v)
	}
	c.cacheMu.RUnlock()

	c.bus.UpdateCollectorStatus("vessels", CollectorStatus{
		Name:         "Maritime AIS Stream",
		Enabled:      false,
		ActiveCount:  len(cached),
		LastRefresh:  time.Now().UTC(),
		LastError:    "Keine AIS-Quelle konfiguriert; es werden keine Schiffsdaten empfangen.",
		SourceStatus: "OFFLINE",
	})

	return cached, nil
}

func (c *VesselCollector) fetchDigitrafficAIS(ctx context.Context) ([]GeoEntity, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://meri.digitraffic.fi/api/ais/v1/locations", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "VGT-Aethel-GEOINT/5.0")
	req.Header.Set("Digitraffic-User", "VGT-Aethel-GEOINT/5.0")
	req.Header.Set("Accept", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("digitraffic ais returned status %d", resp.StatusCode)
	}

	body, err := readBoundedBody(resp.Body, 16*1024*1024)
	if err != nil {
		return nil, err
	}

	var collection struct {
		Features []struct {
			Geometry struct {
				Coordinates []float64 `json:"coordinates"`
			} `json:"geometry"`
			Properties struct {
				MMSI              int64   `json:"mmsi"`
				SOG               float64 `json:"sog"`
				COG               float64 `json:"cog"`
				Heading           int     `json:"heading"`
				NavStat           int     `json:"navStat"`
				TimeSec           int64   `json:"time"`
				TimestampExternal int64   `json:"timestampExternal"`
			} `json:"properties"`
		} `json:"features"`
	}
	if err := json.Unmarshal(body, &collection); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	cutoff := now.Add(-30 * time.Minute)
	vessels := make([]GeoEntity, 0, min(800, len(collection.Features)))
	for _, feat := range collection.Features {
		if len(feat.Geometry.Coordinates) < 2 || feat.Properties.MMSI <= 0 {
			continue
		}
		lon := feat.Geometry.Coordinates[0]
		lat := feat.Geometry.Coordinates[1]
		if (lat == 0 && lon == 0) || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
			continue
		}
		stamp := now
		if feat.Properties.TimestampExternal > 0 {
			stamp = time.UnixMilli(feat.Properties.TimestampExternal).UTC()
		} else if feat.Properties.TimeSec > 0 {
			stamp = time.Unix(feat.Properties.TimeSec, 0).UTC()
		}
		if stamp.Before(cutoff) {
			continue
		}
		heading := float64(feat.Properties.Heading)
		if heading <= 0 || heading >= 360 || feat.Properties.Heading == 511 {
			heading = feat.Properties.COG
		}
		mmsi := fmt.Sprintf("%d", feat.Properties.MMSI)
		vessels = append(vessels, GeoEntity{
			ID:     "vessel:" + mmsi,
			Type:   TypeVessel,
			Source: "digitraffic.fi",
			Label:  "VESSEL-" + mmsi,
			Position: GeoPosition{
				Latitude:  lat,
				Longitude: lon,
				Heading:   heading,
				Velocity:  feat.Properties.SOG * 0.514444,
				Course:    feat.Properties.COG,
			},
			Timestamp:      stamp,
			Freshness:      1.0,
			Confidence:     94,
			Classification: "VESSEL_GENERAL",
			Metadata: map[string]any{
				"mmsi":        mmsi,
				"speed_knots": feat.Properties.SOG,
				"course_deg":  feat.Properties.COG,
				"nav_status":  decodeNavStatus(feat.Properties.NavStat),
			},
		})
	}
	// Prefer underway vessels over stationary anchored hulls if capped.
	sort.Slice(vessels, func(i, j int) bool {
		return vessels[i].Position.Velocity > vessels[j].Position.Velocity
	})
	if len(vessels) > 800 {
		vessels = vessels[:800]
	}
	return vessels, nil
}

func classifyAISType(code int) string {
	switch {
	case code >= 70 && code <= 79:
		return "CARGO_VESSEL"
	case code >= 80 && code <= 89:
		return "TANKER"
	case code >= 60 && code <= 69:
		return "PASSENGER"
	case code >= 30 && code <= 39:
		return "FISHING"
	case code == 52:
		return "TUG"
	case code == 35:
		return "MILITARY_VESSEL"
	case code >= 50 && code <= 59:
		return "PILOT_SPECIAL"
	case code >= 36 && code <= 37:
		return "YACHT_SAILING"
	default:
		return "VESSEL_GENERAL"
	}
}

func decodeNavStatus(status int) string {
	switch status {
	case 0:
		return "Under way using engine"
	case 1:
		return "At anchor"
	case 2:
		return "Not under command"
	case 3:
		return "Restricted manoeuvrability"
	case 5:
		return "Moored"
	case 8:
		return "Under way sailing"
	default:
		return "Normal Operations"
	}
}
