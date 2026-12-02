package geoint

import (
	"math"
	"sort"
	"time"
)

// RecordCorrelation appends an active correlation event
func (b *GeoEntityBus) RecordCorrelation(event CorrelatedEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if event.ID == "" {
		event.ID = "corr-" + time.Now().UTC().Format("20060102-150405.000")
	}
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now().UTC()
	}
	b.correlations[event.ID] = event
}

// ListCorrelations returns all active correlated events
func (b *GeoEntityBus) ListCorrelations(limit int) []CorrelatedEvent {
	b.mu.RLock()
	defer b.mu.RUnlock()

	result := make([]CorrelatedEvent, 0, len(b.correlations))
	for _, c := range b.correlations {
		result = append(result, c)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})
	if limit > 0 && len(result) > limit {
		return result[:limit]
	}
	return result
}

// UpdateCollectorStatus updates health metrics for a collector
func (b *GeoEntityBus) UpdateCollectorStatus(name string, status CollectorStatus) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.collectors[name] = status
}

// GetStatus returns the overall health and summary stats of the GEOINT engine
func (b *GeoEntityBus) GetStatus() GeoIntSystemStatus {
	b.mu.RLock()
	defer b.mu.RUnlock()

	typeCounts := make(map[GeoEntityType]int)
	for t, ids := range b.byType {
		typeCounts[t] = len(ids)
	}

	collectorsCopy := make(map[string]CollectorStatus, len(b.collectors))
	for k, v := range b.collectors {
		collectorsCopy[k] = v
	}

	return GeoIntSystemStatus{
		TotalEntities:    len(b.entities),
		TypeCounts:       typeCounts,
		Collectors:       collectorsCopy,
		Correlations:     len(b.correlations),
		BusSubscribers:   len(b.subscribers),
		LastUpdated:      time.Now().UTC(),
		SnapshotRevision: b.revision,
	}
}

// Subscribe creates a channel receiving all entity updates
func (b *GeoEntityBus) Subscribe() chan GeoEntity {
	b.mu.Lock()
	defer b.mu.Unlock()

	ch := make(chan GeoEntity, 128)
	b.subscribers[ch] = struct{}{}
	return ch
}

// Unsubscribe removes a subscription channel
func (b *GeoEntityBus) Unsubscribe(ch chan GeoEntity) {
	b.mu.Lock()
	defer b.mu.Unlock()

	delete(b.subscribers, ch)
	close(ch)
}

// HaversineDistance calculates great circle distance in kilometers
func HaversineDistance(lat1, lon1, lat2, lon2 float64) float64 {
	dLat := (lat2 - lat1) * DegToRad
	dLon := (lon2 - lon1) * DegToRad
	rLat1 := lat1 * DegToRad
	rLat2 := lat2 * DegToRad

	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(rLat1)*math.Cos(rLat2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return EarthRadiusKm * c
}

// InitialBearing calculates the forward azimuth bearing from point 1 to point 2 in degrees (0-360)
func InitialBearing(lat1, lon1, lat2, lon2 float64) float64 {
	rLat1 := lat1 * DegToRad
	rLat2 := lat2 * DegToRad
	dLon := (lon2 - lon1) * DegToRad

	y := math.Sin(dLon) * math.Cos(rLat2)
	x := math.Cos(rLat1)*math.Sin(rLat2) - math.Sin(rLat1)*math.Cos(rLat2)*math.Cos(dLon)
	brng := math.Atan2(y, x) * RadToDeg
	return math.Mod(brng+360.0, 360.0)
}
