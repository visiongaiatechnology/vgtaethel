// STATUS: DIAMANT VGT SUPREME
package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

func (s *SentinelDaemon) checkAsteroidsNASA() {
	todayStr := time.Now().Format("2006-01-02")
	resp, err := http.Get(fmt.Sprintf("https://api.nasa.gov/neo/rest/v1/feed?start_date=%s&end_date=%s&api_key=DEMO_KEY", todayStr, todayStr))
	if err != nil {
		return
	}
	defer resp.Body.Close()

	var neoData struct {
		NearEarthObjects map[string][]struct {
			ID                     string `json:"id"`
			Name                   string `json:"name"`
			IsPotentiallyHazardous bool   `json:"is_potentially_hazardous_asteroid"`
		} `json:"near_earth_objects"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&neoData); err != nil {
		return
	}

	for _, objects := range neoData.NearEarthObjects {
		for _, obj := range objects {
			if !obj.IsPotentiallyHazardous {
				continue
			}
			alert := EmergencyAlert{
				ID:             fmt.Sprintf("nasa_neo_%s", obj.ID),
				Title:          fmt.Sprintf("☄️ POTENZIELL GEFÄHRLICHER ASTEROID (NASA NEO): %s", obj.Name),
				Description:    fmt.Sprintf("NASA Near-Earth Object Web Service hat potenziell gefährlichen Nahvorbeiflug von Asteroid %s registriert.", obj.Name),
				City:           "Erdbahn / Space",
				Country:        "Global Monitor",
				Severity:       SeverityElevated,
				RiskScore:      70,
				Source:         "NASA NEAR-EARTH OBJECT PROGRAM",
				Timestamp:      time.Now().Format(time.RFC3339),
				IsExistential:  false,
				VoiceAlertText: fmt.Sprintf("Achtung Operator. NASA Asteroiden-Hinweis: Potenziell gefährlicher Near-Earth Object %s erfasst.", obj.Name),
				LocalMatch:     false,
			}
			s.AddAlert(alert)
		}
	}
}

func (s *SentinelDaemon) checkVolcanoesNASA(city, country string) {
	if !hasConfiguredHome(city, country) {
		return
	}

	resp, err := http.Get("https://eonet.gsfc.nasa.gov/api/v3/categories/volcanoes")
	if err != nil {
		return
	}
	defer resp.Body.Close()

	var eonetData struct {
		Events []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"events"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&eonetData); err != nil {
		return
	}

	for _, ev := range eonetData.Events {
		cityMatch, countryMatch := matchUserLocation(ev.Title, city, country)
		if !cityMatch && !countryMatch {
			continue
		}
		severity := SeverityElevated
		if cityMatch {
			severity = SeverityHigh
		}
		alert := EmergencyAlert{
			ID:             fmt.Sprintf("nasa_eonet_volcano_%s", ev.ID),
			Title:          fmt.Sprintf("🌋 VULKANAUSBRUCH / ASCHEWOLKE (NASA EONET): %s", ev.Title),
			Description:    fmt.Sprintf("NASA Earth Observatory Network meldet aktiven Vulkanausbruch im Bezug zu deinem Standort: %s.", ev.Title),
			City:           city,
			Country:        country,
			Severity:       severity,
			RiskScore:      80,
			Source:         "NASA EONET VOLCANO MONITOR",
			Timestamp:      time.Now().Format(time.RFC3339),
			IsExistential:  false,
			VoiceAlertText: fmt.Sprintf("Achtung Operator. NASA EONET Vulkanausbruch-Warnung nahe deinem Standort: %s.", ev.Title),
			LocalMatch:     cityMatch,
		}
		s.AddAlert(alert)
	}
}

func (s *SentinelDaemon) checkConflictTerrorFeeds(city, country string) {
	// Geopolitical Conflict / Terror threat scanner placeholder for OSINT integration
}

func HandleSentinelAlerts(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		alerts := SharedSentinel.GetAlerts()
		city, country := SharedSentinel.GetLocation()
		json.NewEncoder(w).Encode(map[string]interface{}{
			"status":  "success",
			"alerts":  alerts,
			"city":    city,
			"country": country,
		})
	} else if r.Method == http.MethodPost {
		var req struct {
			City    string `json:"city"`
			Country string `json:"country"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			SharedSentinel.SetLocation(req.City, req.Country)
		}
		json.NewEncoder(w).Encode(map[string]string{"status": "success"})
	} else {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
	}
}
