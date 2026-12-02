// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/dashboard/dashboard.go
// Purpose: The dashboard's stable ViewModel (SPH-052).
//
// Before this the dashboard app fanned out to six endpoints itself and reassembled the
// cards in the browser. That made every consumer re-implement the same states, mixed data
// access with presentation, and made the "is this source reachable" question a frontend
// concern. This service aggregates the six sources into typed widgets with explicit status
// (ok, empty, error, unavailable), so the UI renders one contract and the backend decides
// what "no data" means.
//
// Sources are injected functions. The handler supplies live ones (Sphere engines, agents,
// providers); tests supply fakes. That is what makes failure and empty paths testable
// without a network or a running workspace.

package dashboard

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go-aethel/sphere"
)

// Status is the widget state. There is no "unknown" default: a widget that could not be
// produced says why.
type Status string

const (
	StatusOK          Status = "ok"
	StatusEmpty       Status = "empty"
	StatusError       Status = "error"
	StatusUnavailable Status = "unavailable"
)

// SourceResult is what one source reports when it has data (or a defined empty state).
type SourceResult struct {
	Value  string
	Detail string
	// ObjectID is the stored object the widget represents, when there is one. It enables an
	// entity deep link (dashboard -> app -> that object); empty means "no entity to open".
	ObjectID string
	// Empty means the source is reachable and answered "nothing recorded". It is not an
	// error, and the UI must not invent a value for it.
	Empty bool
}

// Widget is one dashboard card ViewModel.
type Widget struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Status    Status    `json:"status"`
	Source    string    `json:"source"`
	Value     string    `json:"value,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	AppID     string    `json:"app_id,omitempty"`
	ObjectID  string    `json:"object_id,omitempty"`
	Error     string    `json:"error,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Sources are the six data providers. A nil function is a legitimate "not configured"
// state and becomes StatusUnavailable instead of a hidden card.
type Sources struct {
	Travel   func() (SourceResult, error)
	Plans    func() (SourceResult, error)
	Research func() (SourceResult, error)
	Runs     func() (SourceResult, error)
	Markets  func() (SourceResult, error)
	Weather  func(city string) (SourceResult, error)
}

// Summary counts the widget states so the header badge can be computed from evidence.
type Summary struct {
	Total       int       `json:"total"`
	OK          int       `json:"ok"`
	Empty       int       `json:"empty"`
	Error       int       `json:"error"`
	Unavailable int       `json:"unavailable"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Snapshot is the whole dashboard response.
type Snapshot struct {
	Widgets []Widget `json:"widgets"`
	Summary Summary  `json:"summary"`
	City    string   `json:"city,omitempty"`
}

// definition is the one place a dashboard card is described. The snapshot and the served
// widget manifest are both derived from this list, so a card cannot exist in one and be
// missing from the other.
type definition struct {
	id     string
	title  string
	source string
	appID  string
	// objectType is the stored Sphere entity the card deep-links to; empty when the card has
	// no entity (markets, weather) and therefore cannot offer an entity link.
	objectType sphere.ObjectType
	// capability is the Sphere capability the operator's card depends on. The manifest
	// validation requires the deep-link app to advertise exactly this capability.
	capability string
	load       func(sources Sources, city string) (SourceResult, error)
}

var definitions = []definition{
	{id: "travel", title: "AKTIVE REISE", source: "Trips", appID: "travel", objectType: sphere.TypeTrip, capability: "travel.read", load: func(sources Sources, _ string) (SourceResult, error) {
		if sources.Travel == nil {
			return SourceResult{}, errNotConfigured
		}
		return sources.Travel()
	}},
	{id: "planner", title: "MASTER PLANNER", source: "Plans", appID: "planner", objectType: sphere.TypePlan, capability: "planner.read", load: func(sources Sources, _ string) (SourceResult, error) {
		if sources.Plans == nil {
			return SourceResult{}, errNotConfigured
		}
		return sources.Plans()
	}},
	{id: "research", title: "RESEARCH", source: "Research", appID: "research", objectType: sphere.TypeProject, capability: "research.read", load: func(sources Sources, _ string) (SourceResult, error) {
		if sources.Research == nil {
			return SourceResult{}, errNotConfigured
		}
		return sources.Research()
	}},
	{id: "runs", title: "AGENT RUNS", source: "Runs", appID: "runs", objectType: sphere.TypeRun, capability: "run.read", load: func(sources Sources, _ string) (SourceResult, error) {
		if sources.Runs == nil {
			return SourceResult{}, errNotConfigured
		}
		return sources.Runs()
	}},
	{id: "markets", title: "MÄRKTE // PULSE", source: "Markets", appID: "market", capability: "market.read", load: func(sources Sources, _ string) (SourceResult, error) {
		if sources.Markets == nil {
			return SourceResult{}, errNotConfigured
		}
		return sources.Markets()
	}},
	{id: "weather", title: "WETTER", source: "Weather", appID: "weather", capability: "weather.read", load: func(sources Sources, city string) (SourceResult, error) {
		if sources.Weather == nil {
			return SourceResult{}, errNotConfigured
		}
		return sources.Weather(city)
	}},
}

type sentinelError string

func (e sentinelError) Error() string { return string(e) }

const errNotConfigured sentinelError = "source is not configured"

// Service aggregates one Sources set.
type Service struct {
	sources Sources
}

// NewService returns an aggregator over sources.
func NewService(sources Sources) *Service {
	return &Service{sources: sources}
}

// Snapshot produces the widgets. It never panics: a source that panics becomes an error
// widget, because a crashed provider must not take the whole dashboard down.
func (service *Service) Snapshot(city string) Snapshot {
	now := time.Now().UTC()
	snapshot := Snapshot{
		Widgets: make([]Widget, 0, len(definitions)),
		City:    strings.TrimSpace(city),
	}
	if service == nil {
		service = &Service{}
	}
	for _, def := range definitions {
		widget := Widget{
			ID:        def.id,
			Title:     def.title,
			Source:    def.source,
			AppID:     def.appID,
			UpdatedAt: now,
		}
		result, err := safeLoad(def, service.sources, snapshot.City)
		switch {
		case err == errNotConfigured:
			widget.Status = StatusUnavailable
			widget.Value = "NICHT KONFIGURIERT"
			widget.Detail = "Diese Quelle ist in diesem Build nicht verdrahtet."
		case err != nil:
			widget.Status = StatusError
			widget.Value = "NICHT ERREICHBAR"
			widget.Error = boundedError(err.Error())
			widget.Detail = def.source + ": " + widget.Error
		case result.Empty:
			widget.Status = StatusEmpty
			widget.Value = result.Value
			widget.Detail = result.Detail
		default:
			widget.Status = StatusOK
			widget.Value = result.Value
			widget.Detail = result.Detail
			widget.ObjectID = result.ObjectID
		}
		snapshot.Widgets = append(snapshot.Widgets, widget)
		switch widget.Status {
		case StatusOK:
			snapshot.Summary.OK++
		case StatusEmpty:
			snapshot.Summary.Empty++
		case StatusError:
			snapshot.Summary.Error++
		case StatusUnavailable:
			snapshot.Summary.Unavailable++
		}
		snapshot.Summary.Total++
	}
	snapshot.Summary.UpdatedAt = now
	return snapshot
}

func safeLoad(def definition, sources Sources, city string) (result SourceResult, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = SourceResult{}
			err = sentinelError("source panicked")
		}
	}()
	return def.load(sources, city)
}

// boundedError keeps an error message displayable and free of newlines/control noise.
func boundedError(message string) string {
	message = strings.Join(strings.Fields(message), " ")
	// Provider errors can contain arbitrary control bytes. They are not displayable and are
	// stripped here; the fuzz test found that Fields alone only removes whitespace.
	message = strings.Map(func(runeValue rune) rune {
		if unicode.IsControl(runeValue) {
			return -1
		}
		return runeValue
	}, message)
	message = strings.TrimSpace(message)
	if utf8.RuneCountInString(message) > 240 {
		runes := []rune(message)
		message = string(runes[:240]) + "…"
	}
	if message == "" {
		message = "unbekannter Fehler"
	}
	return message
}
