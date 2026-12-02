package osint

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"go-aethel/intelligence"
	"go-aethel/intelligence/connectors"
)

// volcanoConnector is a dedicated eruption feed: NASA EONET open events filtered to volcanoes.
// Erupting / open volcanic events are tagged for always-red globe markers.
type volcanoConnector struct {
	mu   sync.Mutex
	last time.Time
}

func (c *volcanoConnector) Descriptor() connectors.Descriptor {
	return connectors.Descriptor{
		Name:            "builtin-volcano",
		Version:         "1.0.0",
		SourceTypes:     []string{"json", "api"},
		Permissions:     []string{"network.fetch.public"},
		PollingInterval: 30 * time.Minute,
		RateLimitPerMin: 40,
		Regions:         []string{"global"},
		LicenseInfo:     "NASA EONET volcano category; AETHEL local ingest only",
		Policy:          connectors.PublicOSINTPolicy("US-government-work", "", 40, time.Minute, 365*24*time.Hour),
		TrustTier:       connectors.TrustBuiltIn,
		Activated:       true,
	}
}

func (c *volcanoConnector) HealthCheck() error { return nil }

func (c *volcanoConnector) Fetch() ([]intelligence.Observation, error) {
	c.mu.Lock()
	if !c.last.IsZero() && time.Since(c.last) < 3*time.Minute {
		c.mu.Unlock()
		return []intelligence.Observation{}, nil
	}
	c.last = time.Now().UTC()
	c.mu.Unlock()

	const url = "https://eonet.gsfc.nasa.gov/api/v3/events?status=open&category=volcanoes&limit=40"
	if err := validatePublicCollectorURL(url); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "VGT-AETHEL-OSINT/1.0 (volcano connector)")
	req.Header.Set("Accept", "application/json")
	client := newSafeCollectorHTTPClient()
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("volcano eonet http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var payload struct {
		Events []struct {
			ID         string `json:"id"`
			Title      string `json:"title"`
			Link       string `json:"link"`
			Categories []struct {
				Title string `json:"title"`
			} `json:"categories"`
			Geometry []struct {
				Date        string    `json:"date"`
				Coordinates []float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"events"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]intelligence.Observation, 0, 40)
	for i, ev := range payload.Events {
		if i >= 40 || strings.TrimSpace(ev.Title) == "" {
			continue
		}
		var lat, lon float64
		var observed time.Time
		found := false
		for gi := len(ev.Geometry) - 1; gi >= 0; gi-- {
			g := ev.Geometry[gi]
			if len(g.Coordinates) < 2 {
				continue
			}
			lon, lat = g.Coordinates[0], g.Coordinates[1]
			if !validHazardCoordinates(lat, lon) {
				continue
			}
			if t, err := time.Parse(time.RFC3339, g.Date); err == nil {
				observed = t.UTC()
			}
			found = true
			break
		}
		if !found {
			continue
		}
		if observed.IsZero() {
			observed = time.Now().UTC()
		}
		raw := fmt.Sprintf("[volcano erupting] %s | category Volcanoes | %s", ev.Title, strings.TrimSpace(ev.Link))
		id := strings.TrimSpace(ev.ID)
		if id == "" {
			id = fmt.Sprintf("volcano-%d", i)
		}
		out = append(out, intelligence.Observation{
			ID: "volcano-" + id, SourceID: "nasa-eonet-volcano", RawText: raw,
			ObservedAt: observed, Latitude: lat, Longitude: lon, Domain: "geo",
		})
	}
	return out, nil
}

// RegisterAllConnectors registers the policy-gated built-in collection catalog.
func RegisterAllConnectors() {
	_ = connectors.Register(&builtinRSSConnector{})
	_ = connectors.Register(&domainRSSConnector{name: "builtin-cyber", domain: "cyber"})
	_ = connectors.Register(&domainRSSConnector{name: "builtin-geo", domain: "geo"})
	_ = connectors.Register(&domainRSSConnector{name: "builtin-economic", domain: "economic"})
	_ = connectors.Register(&domainRSSConnector{name: "builtin-humanitarian", domain: "humanitarian"})
	_ = connectors.Register(&usgsConnector{})
	_ = connectors.Register(&eonetConnector{})
	_ = connectors.Register(&volcanoConnector{})
	_ = connectors.Register(&sharedStoreConnector{})
	_ = connectors.Register(&cisaKEVConnector{})
	_ = connectors.Register(&reliefWebConnector{})
	_ = connectors.Register(newOFACActionsConnector())
	_ = connectors.Register(newFAANASConnector())
	_ = connectors.Register(newUSCGBNMConnector())
}
