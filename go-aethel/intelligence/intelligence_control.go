package intelligence

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// LiveNexusContext is a compatibility shim. World-event chat MUST use
// SharedIntelStore.LiveNexusContext (unified model). When SharedIntelStore is set,
// this delegates there so legacy callers cannot diverge from the globe/handlers.
// When unset, still labels legacy rows as RAW proposals (never verified facts).
func (s *IntelligenceStore) LiveNexusContext(limit int) string {
	if SharedIntelStore != nil {
		return SharedIntelStore.LiveNexusContext(limit)
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 20 {
		limit = 20
	}
	d := s.Snapshot()
	var b strings.Builder
	b.WriteString("LEGACY FALLBACK NEXUS (SharedIntelStore unavailable)\n")
	b.WriteString("Layers: RAW OBSERVATION | INFERENCE | VERIFIED — verified only with sealed case evidence\n")
	alerts := s.Alerts()
	b.WriteString("Alerts: " + strconv.Itoa(len(alerts)) + " | Legacy events: " + strconv.Itoa(len(d.Events)) + "\n")
	for i, event := range d.Events {
		if i >= limit {
			break
		}
		// Legacy IntelligenceEvent is a proposed observation/signal, not a verified finding.
		status := strings.TrimSpace(event.Status)
		if status == "" {
			status = "proposed"
		}
		layer := "RAW/INFERENCE"
		if status == "verified" || status == "committed" {
			layer = "INFERENCE (not auto-verified)"
		}
		b.WriteString(fmt.Sprintf("- [%s][%s] %s | source=%s | confidence=%d%% | status=%s\n",
			layer, event.ID, event.Title, event.Source, event.Confidence, status))
	}
	b.WriteString("VERIFIED FINDINGS: none unless case evidence is sealed and reviewed.\n")
	b.WriteString("All items above are source-labelled proposals unless case evidence says otherwise.")
	return b.String()
}

func (s *IntelligenceStore) FocusGlobalWatch(latitude, longitude, zoom float64, label string) error {
	if latitude < -90 || latitude > 90 || longitude < -180 || longitude > 180 || zoom < 0.5 || zoom > 3 {
		return errors.New("global watch focus coordinates or zoom are invalid")
	}
	if s.bus == nil {
		return errors.New("global watch bus unavailable")
	}
	s.bus.PublishGlobalWatchCommand(GlobalWatchCommand{Action: "focus", Latitude: latitude, Longitude: longitude, Zoom: zoom, Label: strings.TrimSpace(label)})
	return nil
}

func (s *IntelligenceStore) SetGlobalWatchLayer(layer string, enabled bool) error {
	layer = strings.ToLower(strings.TrimSpace(layer))
	allowed := map[string]bool{"borders": true, "cameras": true, "satellites": true, "cables": true, "daynight": true, "news": true, "cities": true, "risks": true}
	if !allowed[layer] {
		return errors.New("global watch layer is invalid")
	}
	if s.bus == nil {
		return errors.New("global watch bus unavailable")
	}
	s.bus.PublishGlobalWatchCommand(GlobalWatchCommand{Action: "layer", Layer: layer, Enable: &enabled})
	return nil
}

// NavigateUI publishes a command for the frontend to switch viewport (global_watch, sphere, core, personal, …).
func (s *IntelligenceStore) NavigateUI(view string) error {
	view = strings.ToLower(strings.TrimSpace(view))
	allowed := map[string]bool{
		"core": true, "chat": true, "global_watch": true, "globe": true, "sphere": true,
		"personal": true, "case": true, "tasks": true, "settings": true, "memory": true,
		"mail":   true,
		"agents": true, "agent_tracker": true,
	}
	if !allowed[view] {
		return errors.New("navigate view is invalid")
	}
	if s.bus == nil {
		return errors.New("global watch bus unavailable")
	}
	s.bus.PublishGlobalWatchCommand(GlobalWatchCommand{Action: "navigate", View: view})
	return nil
}

// FocusGlobalWatchRegion focuses a named region chip (europe, germany, …).
func (s *IntelligenceStore) FocusGlobalWatchRegion(region string) error {
	region = strings.ToLower(strings.TrimSpace(region))
	if region == "" {
		return errors.New("region is required")
	}
	if s.bus == nil {
		return errors.New("global watch bus unavailable")
	}
	s.bus.PublishGlobalWatchCommand(GlobalWatchCommand{Action: "focus_region", Region: region, Label: region})
	return nil
}

// SetGlobalWatchTimeWindowHours sets the Live Globe feed/pin time filter (0 = all).
func (s *IntelligenceStore) SetGlobalWatchTimeWindowHours(hours float64) error {
	if hours < 0 || hours > 24*30 {
		return errors.New("time window hours out of range")
	}
	if s.bus == nil {
		return errors.New("global watch bus unavailable")
	}
	s.bus.PublishGlobalWatchCommand(GlobalWatchCommand{Action: "time_window", Hours: hours})
	return nil
}

// OpenGlobalWatchReport opens the freestanding report reader with markdown body.
func (s *IntelligenceStore) OpenGlobalWatchReport(title, body string) error {
	if s.bus == nil {
		return errors.New("global watch bus unavailable")
	}
	if len([]rune(body)) > 120000 {
		return errors.New("report body too large")
	}
	s.bus.PublishGlobalWatchCommand(GlobalWatchCommand{
		Action: "open_report",
		Label:  strings.TrimSpace(title),
		Body:   body,
	})
	return nil
}
