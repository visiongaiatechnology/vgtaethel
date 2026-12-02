package intelligence

import (
	"crypto/sha256"
	"fmt"
	"math"
	"strings"
)

func absFloat(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

// classifyDomain applies lightweight deterministic rules to tag raw obs (inference layer, not fact)
func classifyDomain(text, fallback string) string {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "cyber") || strings.Contains(t, "hack") || strings.Contains(t, "ransomware") || strings.Contains(t, "breach"):
		return "cyber"
	case strings.Contains(t, "conflict") || strings.Contains(t, "war") || strings.Contains(t, "strike") || strings.Contains(t, "troop"):
		return "humanitarian"
	case strings.Contains(t, "market") || strings.Contains(t, "stock") || strings.Contains(t, "oil") || strings.Contains(t, "gas") || strings.Contains(t, "price"):
		return "economic"
	case strings.Contains(t, "power") || strings.Contains(t, "grid") || strings.Contains(t, "supply") || strings.Contains(t, "port") || strings.Contains(t, "transport"):
		return "infrastructure"
	case strings.Contains(t, "earthquake") || strings.Contains(t, "[earthquake]") || strings.Contains(t, "volcano") || strings.Contains(t, "[volcano"):
		return "geo"
	case strings.Contains(t, "climate") || strings.Contains(t, "flood") || strings.Contains(t, "storm"):
		return "general"
	}
	if fallback != "" && fallback != "general" {
		return fallback
	}
	return "geo"
}

func classifySeverity(text string) string {
	t := strings.ToLower(text)
	if strings.Contains(t, "major") || strings.Contains(t, "critical") || strings.Contains(t, "severe") || strings.Contains(t, "high alert") || strings.Contains(t, "escalat") {
		return "high"
	}
	if strings.Contains(t, "minor") || strings.Contains(t, "small") {
		return "low"
	}
	return "medium"
}

func contentSHA256(raw string) string {
	digest := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("%x", digest[:])
}

func normalizeHashInput(raw string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(raw))), " ")
}

// normalizeRegionKey maps common aliases onto RiskScore keys used by the region pack.
func normalizeRegionKey(rid string) string {
	u := strings.ToUpper(strings.TrimSpace(rid))
	switch u {
	case "DE", "DEU", "BRD", "DEUTSCHLAND":
		return "GERMANY"
	case "FR", "FRA":
		return "FRANCE"
	case "UA", "UKR":
		return "UKRAINE"
	case "US", "USA", "UNITED STATES":
		return "USA"
	case "GB", "UK", "GBR", "UNITED KINGDOM":
		return "UK"
	case "PL", "POL", "POLAND":
		return "POLAND"
	default:
		return u
	}
}

func safeTitle(s string) string {
	if len(s) > 100 {
		return s[:100]
	}
	return s
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// titlesAreSimilar and haversineDistance for deterministic dedup (no external deps)
func titlesAreSimilar(t1, t2 string) bool {
	left := normalizeEntityName(t1)
	right := normalizeEntityName(t2)
	if left == "" || right == "" {
		return false
	}
	if left == right || tokenJaccard(left, right) >= 0.60 || bigramDice(left, right) >= 0.76 {
		return true
	}
	w1 := strings.Fields(left)
	w2 := strings.Fields(right)
	m1 := make(map[string]bool)
	for _, w := range w1 {
		if len(w) > 3 {
			m1[w] = true
		}
	}
	overlap := 0
	for _, w := range w2 {
		if len(w) > 3 && m1[w] {
			overlap++
		}
	}
	return overlap >= 3
}

func haversineDistance(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLon := (lon2 - lon1) * math.Pi / 180.0
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180.0)*math.Cos(lat2*math.Pi/180.0)*
			math.Sin(dLon/2)*math.Sin(dLon/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return R * c
}

// IngestObservationsBatch ingests connector-produced observations (U6 Fetch path).
func (s *Store) IngestObservationsBatch(obs []Observation) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, o := range obs {
		if strings.TrimSpace(o.ID) == "" || strings.TrimSpace(o.RawText) == "" {
			continue
		}
		// A refresh cycle delivers a burst. Persisting each item separately meant
		// one full sealed write of the whole store per item; the batch writes once.
		if s.hasObservationLocked(o.ID) {
			continue
		}
		s.ingestObservationLocked(o)
		n++
	}
	if n > 0 {
		if err := s.save(); err != nil {
			s.setupErr = err
		}
	}
	return n
}

// appendBoundedUnique appends a value that is not already present and keeps the
// result within the given bound. It preserves order and never drops existing
// entries to make room: once the list is full, further references are ignored.
func appendBoundedUnique(values []string, value string, limit int) []string {
	if value == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	if limit > 0 && len(values) >= limit {
		return values
	}
	return append(values, value)
}
