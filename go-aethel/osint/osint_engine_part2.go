package osint

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"go-aethel/intelligence"
	"go-aethel/security"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func (c *RSSCollector) parseAtom(body []byte) []intelligence.OSINTEvent {
	type atomFeed struct {
		XMLName xml.Name    `xml:"feed"`
		Title   string      `xml:"title"`
		Entries []AtomEntry `xml:"entry"`
	}
	var feed atomFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		cleaned := strings.ReplaceAll(string(body), " xmlns:", " xmlnsX:")
		_ = xml.Unmarshal([]byte(cleaned), &feed)
	}

	var events []intelligence.OSINTEvent
	for i, entry := range feed.Entries {
		if i >= 20 {
			break
		}
		if entry.Title == "" {
			continue
		}
		ts := parseRSSDate(firstNonEmptyRSSDate(entry.Updated, entry.Published))
		if ts.IsZero() {
			continue
		}
		url := entry.Link.Href
		if url == "" {
			url = entry.ID
		}
		id := hashID(c.cfg.Name + url + entry.Title)
		ev := intelligence.OSINTEvent{
			ID:         id,
			Title:      entry.Title,
			Summary:    stripHTML(entry.Summary),
			Source:     feed.Title,
			SourceURL:  c.cfg.URL,
			Domain:     c.cfg.Domain,
			Timestamp:  ts,
			Confidence: 0.75,
			Status:     "raw",
			URL:        url,
		}
		enrichEventGeo(&ev)
		events = append(events, ev)
	}
	return events
}

// ─── OSINT Engine ─────────────────────────────────────────────────────────────

// OSINTEngine manages all collectors and the event cache
type OSINTEngine struct {
	mu              sync.RWMutex
	collectors      []FeedCollector
	configs         []OSINTCollectorConfig
	events          []intelligence.OSINTEvent
	lastRefresh     time.Time
	configPath      string
	refreshInterval time.Duration
	cancel          context.CancelFunc
	onRefresh       func([]intelligence.OSINTEvent)
}

// SetRefreshHook attaches the product-level bridge without coupling the
// collectors to storage, memory, UI, or provider implementations.
func (e *OSINTEngine) SetRefreshHook(hook func([]intelligence.OSINTEvent)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onRefresh = hook
}

// NewOSINTEngine creates a new engine
func NewOSINTEngine(configPath string) *OSINTEngine {
	return &OSINTEngine{
		configPath:      configPath,
		refreshInterval: 5 * time.Minute,
	}
}

// Start loads configuration, initializes collectors, and begins background refresh
func (e *OSINTEngine) Start() {
	if err := e.loadConfigs(); err != nil {
		log.Printf("⚠️ OSINT: Keine Feeds konfiguriert (%v), lade Defaults", err)
		e.configs = defaultFeeds()
		_ = e.saveConfigs()
	}
	// Ensure USGS + EONET volcano collectors exist even on older osint_feeds.json installs.
	if EnsureDefaultHazardCollectors(&e.configs) {
		_ = e.saveConfigs()
		log.Printf("✅ OSINT: USGS Earthquakes + NASA EONET Volcanoes collectors ensured")
	}
	// A stored feed list wins over the built-in defaults, so corrected defaults heal only
	// fresh installations. Retired endpoints are migrated in place, or every existing
	// operator keeps polling dead URLs for ever.
	if MigrateRetiredFeedURLs(&e.configs) {
		_ = e.saveConfigs()
		log.Printf("OSINT: stillgelegte Feed-Endpunkte auf aktuelle Quellen migriert")
	}
	e.buildCollectors()

	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel

	// Initial fetch in background
	go security.ProtectBackgroundTask("osint.initial_refresh", func() {
		if err := e.refresh(ctx); err != nil {
			log.Printf("⚠️ OSINT initial refresh: %v", err)
		}
	})

	// Background refresh loop
	go security.ProtectBackgroundWorker("osint.refresh_loop", func() {
		ticker := time.NewTicker(e.refreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				security.ProtectBackgroundTask("osint.refresh_cycle", func() {
					if err := e.refresh(ctx); err != nil {
						log.Printf("⚠️ OSINT refresh: %v", err)
					}
				})
			}
		}
	})

	log.Printf("✅ OSINT Engine gestartet: %d Collector(s)", len(e.collectors))
}

// Stop halts the engine
func (e *OSINTEngine) Stop() {
	if e.cancel != nil {
		e.cancel()
	}
}

// refresh runs all collectors concurrently and merges results
func (e *OSINTEngine) refresh(ctx context.Context) error {
	e.mu.RLock()
	collectors := make([]FeedCollector, len(e.collectors))
	copy(collectors, e.collectors)
	e.mu.RUnlock()

	if len(collectors) == 0 {
		return nil
	}

	type result struct {
		events []intelligence.OSINTEvent
		err    error
	}

	ch := make(chan result, len(collectors))
	for _, col := range collectors {
		col := col
		go func() {
			ctx2, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			var evts []intelligence.OSINTEvent
			var err error
			// The fan-in below waits for exactly one result per collector, so a
			// contained panic must still publish its result.
			if fault := security.CaptureBackgroundFault("osint.collector."+col.Name(), func() {
				evts, err = col.Collect(ctx2)
			}); fault != nil {
				err = fault
			}
			if err != nil {
				log.Printf("⚠️ OSINT [%s]: %v", col.Name(), err)
			}
			ch <- result{events: evts, err: err}
		}()
	}

	var allEvents []intelligence.OSINTEvent
	for range collectors {
		r := <-ch
		if r.events != nil {
			allEvents = append(allEvents, r.events...)
		}
	}

	// Deduplicate by ID
	seen := make(map[string]bool)
	var deduped []intelligence.OSINTEvent
	for _, ev := range allEvents {
		if ev.Timestamp.IsZero() || ev.Timestamp.After(time.Now().UTC().Add(10*time.Minute)) {
			continue
		}
		if !seen[ev.ID] {
			seen[ev.ID] = true
			deduped = append(deduped, ev)
		}
	}

	deduped = capOSINTEventsByHazardPartition(deduped, 200, 100)

	e.mu.Lock()
	e.events = deduped
	e.lastRefresh = time.Now()
	hook := e.onRefresh
	e.mu.Unlock()
	if hook != nil {
		copyEvents := append([]intelligence.OSINTEvent(nil), deduped...)
		hook(copyEvents)
	}

	log.Printf("✅ OSINT refresh: %d Events von %d Collector(s)", len(deduped), len(collectors))
	return nil
}

// capOSINTEventsByHazardPartition retains up to maxNews general news events and
// maxHazards earthquake/volcano events so high-volume RSS feeds never evict natural hazards.
func capOSINTEventsByHazardPartition(events []intelligence.OSINTEvent, maxNews, maxHazards int) []intelligence.OSINTEvent {
	newsEvents := make([]intelligence.OSINTEvent, 0, len(events))
	hazardEvents := make([]intelligence.OSINTEvent, 0, 64)
	for _, ev := range events {
		if intelligence.DetectNaturalHazard(ev.Source, ev.Title, ev.Summary) != "" {
			hazardEvents = append(hazardEvents, ev)
		} else {
			newsEvents = append(newsEvents, ev)
		}
	}
	sortNewestFirst := func(items []intelligence.OSINTEvent) {
		for i := 0; i < len(items)-1; i++ {
			for j := i + 1; j < len(items); j++ {
				if items[j].Timestamp.After(items[i].Timestamp) {
					items[i], items[j] = items[j], items[i]
				}
			}
		}
	}
	sortNewestFirst(newsEvents)
	sortNewestFirst(hazardEvents)
	if maxNews >= 0 && len(newsEvents) > maxNews {
		newsEvents = newsEvents[:maxNews]
	}
	if maxHazards >= 0 && len(hazardEvents) > maxHazards {
		hazardEvents = hazardEvents[:maxHazards]
	}
	merged := append(newsEvents, hazardEvents...)
	sortNewestFirst(merged)
	return merged
}

// GetEvents returns all current events, optionally filtered by domain
func (e *OSINTEngine) GetEvents(domain string) []intelligence.OSINTEvent {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if domain == "" || domain == "all" {
		result := make([]intelligence.OSINTEvent, len(e.events))
		copy(result, e.events)
		return result
	}
	var filtered []intelligence.OSINTEvent
	for _, ev := range e.events {
		if string(ev.Domain) == domain {
			filtered = append(filtered, ev)
		}
	}
	return filtered
}

// GetEventsWithin returns only events whose source timestamp is inside the
// requested window. A zero window intentionally means all retained events.
func (e *OSINTEngine) GetEventsWithin(domain string, hours float64, now time.Time) []intelligence.OSINTEvent {
	events := e.GetEvents(domain)
	if hours <= 0 {
		return events
	}
	if hours > 720 {
		hours = 720
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	cutoff := now.Add(-time.Duration(hours * float64(time.Hour)))
	result := make([]intelligence.OSINTEvent, 0, len(events))
	for _, event := range events {
		if event.Timestamp.IsZero() || event.Timestamp.Before(cutoff) || event.Timestamp.After(now.Add(10*time.Minute)) {
			continue
		}
		result = append(result, event)
	}
	return result
}

// GetLastRefresh returns the time of the last refresh
func (e *OSINTEngine) GetLastRefresh() time.Time {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.lastRefresh
}

// GetConfigs returns all collector configs
func (e *OSINTEngine) GetConfigs() []OSINTCollectorConfig {
	e.mu.RLock()
	defer e.mu.RUnlock()
	result := make([]OSINTCollectorConfig, len(e.configs))
	copy(result, e.configs)
	return result
}

// AddCollector adds a new RSS collector config and rebuilds
func (e *OSINTEngine) AddCollector(cfg OSINTCollectorConfig) error {
	cfg.Type = strings.ToLower(strings.TrimSpace(cfg.Type))
	if cfg.Type == "" {
		cfg.Type = "rss"
	}
	if cfg.Type != "rss" && cfg.Type != "atom" && cfg.Type != CollectorTypeTelegram && cfg.Type != CollectorTypeEarthquakeGeoJSON && cfg.Type != CollectorTypeVolcanoEONET {
		return errors.New("collector type is not supported")
	}
	if cfg.Type == CollectorTypeEarthquakeGeoJSON || cfg.Type == CollectorTypeVolcanoEONET {
		cfg.Domain = intelligence.DomainGeo
	}
	if cfg.Type == CollectorTypeTelegram {
		canonical, err := normalizeTelegramPublicURL(cfg.URL)
		if err != nil {
			return err
		}
		cfg.URL = canonical
	} else if err := validatePublicCollectorURL(cfg.URL); err != nil {
		return err
	}
	if len([]rune(strings.TrimSpace(cfg.Name))) < 3 || len([]rune(cfg.Name)) > 120 {
		return errors.New("collector name must be between 3 and 120 characters")
	}
	e.mu.Lock()
	// Check for duplicate name
	for _, existing := range e.configs {
		if existing.Name == cfg.Name {
			e.mu.Unlock()
			return fmt.Errorf("collector '%s' existiert bereits", cfg.Name)
		}
	}
	cfg.Enabled = true
	e.configs = append(e.configs, cfg)
	e.mu.Unlock()
	e.buildCollectors()
	return e.saveConfigs()
}

// RemoveCollector removes a collector by name
func (e *OSINTEngine) RemoveCollector(name string) error {
	e.mu.Lock()
	var newConfigs []OSINTCollectorConfig
	found := false
	for _, cfg := range e.configs {
		if cfg.Name == name {
			found = true
		} else {
			newConfigs = append(newConfigs, cfg)
		}
	}
	if !found {
		e.mu.Unlock()
		return fmt.Errorf("collector '%s' nicht gefunden", name)
	}
	e.configs = newConfigs
	e.mu.Unlock()
	e.buildCollectors()
	return e.saveConfigs()
}

// RefreshNow triggers an immediate refresh
func (e *OSINTEngine) RefreshNow(ctx context.Context) error {
	return e.refresh(ctx)
}

// buildCollectors rebuilds the collector list from configs
func (e *OSINTEngine) buildCollectors() {
	e.mu.Lock()
	defer e.mu.Unlock()
	var collectors []FeedCollector
	for _, cfg := range e.configs {
		if !cfg.Enabled {
			continue
		}
		if err := validatePublicCollectorURL(cfg.URL); err != nil {
			log.Printf("[OSINT] collector %q disabled: %v", cfg.Name, err)
			continue
		}
		cfg := cfg
		switch cfg.Type {
		case "rss", "atom", "":
			collectors = append(collectors, NewRSSCollector(cfg))
		case CollectorTypeTelegram:
			collectors = append(collectors, NewTelegramCollector(cfg))
		case CollectorTypeEarthquakeGeoJSON, CollectorTypeVolcanoEONET:
			collectors = append(collectors, NewHazardJSONCollector(cfg))
		}
	}
	e.collectors = collectors
}

// loadConfigs reads collector configurations from disk
func (e *OSINTEngine) loadConfigs() error {
	data, err := os.ReadFile(e.configPath)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &e.configs); err != nil {
		return err
	}
	// Migration: inject reliable hazard sources if operator config pre-dates them.
	_ = EnsureDefaultHazardCollectors(&e.configs)
	return nil
}

// saveConfigs persists collector configurations to disk
func (e *OSINTEngine) saveConfigs() error {
	e.mu.RLock()
	configs := make([]OSINTCollectorConfig, len(e.configs))
	copy(configs, e.configs)
	e.mu.RUnlock()

	data, err := json.MarshalIndent(configs, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(e.configPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".osint-collectors-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(data)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmpName, e.configPath)
}

// ─── Default Feed List ────────────────────────────────────────────────────────

// DefaultHazardCollectors are reliable public seismic / volcanic feeds for the Live Globe.
// Wired into the OSINT engine (same path Global Watch polls via /v1/osint/feeds).
func DefaultHazardCollectors() []OSINTCollectorConfig {
	return []OSINTCollectorConfig{
		{
			Name: "USGS Earthquakes (all day)", Type: CollectorTypeEarthquakeGeoJSON,
			URL:    "https://earthquake.usgs.gov/earthquakes/feed/v1.0/summary/all_day.geojson",
			Domain: intelligence.DomainGeo, Enabled: true, Priority: 5,
		},
		{
			// Significant quakes as a second reliable band (M4.5+) if all_day is dense.
			Name: "USGS Earthquakes M4.5+ (day)", Type: CollectorTypeEarthquakeGeoJSON,
			URL:    "https://earthquake.usgs.gov/earthquakes/feed/v1.0/summary/4.5_day.geojson",
			Domain: intelligence.DomainGeo, Enabled: true, Priority: 5,
		},
		{
			Name: "NASA EONET Volcanoes (open)", Type: CollectorTypeVolcanoEONET,
			URL:    "https://eonet.gsfc.nasa.gov/api/v3/events?status=open&category=volcanoes&limit=40",
			Domain: intelligence.DomainGeo, Enabled: true, Priority: 5,
		},
	}
}
