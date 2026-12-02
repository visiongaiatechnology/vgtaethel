package osint

// STATUS: DIAMANT VGT SUPREME

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

type ShadowPercent int

func (p *ShadowPercent) UnmarshalJSON(data []byte) error {
	text := strings.TrimSpace(string(data))
	if text == "" || text == "null" {
		return errors.New("SHADOW percentage is missing")
	}
	percentSuffix := false
	if strings.HasPrefix(text, "\"") {
		var value string
		if err := json.Unmarshal(data, &value); err != nil {
			return errors.New("invalid SHADOW percentage string")
		}
		text = strings.TrimSpace(value)
		percentSuffix = strings.HasSuffix(text, "%")
		text = strings.TrimSpace(strings.TrimSuffix(text, "%"))
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return errors.New("invalid SHADOW percentage")
	}
	if !percentSuffix && value >= 0 && value <= 1 {
		value *= 100
	}
	if value < 0 || value > 100 {
		return errors.New("SHADOW percentage outside 0-100 boundary")
	}
	*p = ShadowPercent(math.Round(value))
	return nil
}

type ShadowText string

func (t *ShadowText) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return errors.New("invalid SHADOW narrative")
	}
	normalized, err := normalizeShadowText(value, 0)
	if err != nil {
		return err
	}
	*t = ShadowText(normalized)
	return nil
}

func normalizeShadowText(value any, depth int) (string, error) {
	if depth > 4 {
		return "", errors.New("SHADOW narrative nesting boundary exceeded")
	}
	switch typed := value.(type) {
	case nil:
		return "", nil
	case string:
		return strings.TrimSpace(typed), nil
	case json.Number:
		return typed.String(), nil
	case bool:
		return strconv.FormatBool(typed), nil
	case []any:
		if len(typed) > 64 {
			return "", errors.New("SHADOW narrative list boundary exceeded")
		}
		parts := make([]string, 0, len(typed))
		for _, entry := range typed {
			text, err := normalizeShadowText(entry, depth+1)
			if err != nil {
				return "", err
			}
			if text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n- "), nil
	case map[string]any:
		if len(typed) > 64 {
			return "", errors.New("SHADOW narrative object boundary exceeded")
		}
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			text, err := normalizeShadowText(typed[key], depth+1)
			if err != nil {
				return "", err
			}
			if text != "" {
				parts = append(parts, strings.TrimSpace(key)+": "+text)
			}
		}
		return strings.Join(parts, "\n"), nil
	default:
		return "", errors.New("unsupported SHADOW narrative type")
	}
}

type ShadowStringList []string

func (s *ShadowStringList) UnmarshalJSON(data []byte) error {
	var values []string
	if err := json.Unmarshal(data, &values); err == nil {
		*s = cleanShadowStringList(values)
		return nil
	}
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return errors.New("invalid SHADOW string list")
	}
	*s = cleanShadowStringList([]string{value})
	return nil
}

func cleanShadowStringList(values []string) ShadowStringList {
	if len(values) > 80 {
		values = values[:80]
	}
	result := make(ShadowStringList, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" && len(value) <= 512 {
			result = append(result, value)
		}
	}
	return result
}

type ShadowRegions []ShadowRegionAssessment
type ShadowConflictLinks []ShadowConflictLink
type ShadowForecasts []ShadowForecast

func (v *ShadowRegions) UnmarshalJSON(data []byte) error {
	values, err := unmarshalShadowOneOrMany[ShadowRegionAssessment](data)
	*v = values
	return err
}

func (v *ShadowConflictLinks) UnmarshalJSON(data []byte) error {
	values, err := unmarshalShadowOneOrMany[ShadowConflictLink](data)
	*v = values
	return err
}

func (v *ShadowForecasts) UnmarshalJSON(data []byte) error {
	values, err := unmarshalShadowOneOrMany[ShadowForecast](data)
	*v = values
	return err
}

func unmarshalShadowOneOrMany[T any](data []byte) ([]T, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return []T{}, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var values []T
		if err := json.Unmarshal(data, &values); err != nil {
			return nil, err
		}
		return values, nil
	}
	if strings.HasPrefix(trimmed, "{") {
		var value T
		if err := json.Unmarshal(data, &value); err != nil {
			return nil, err
		}
		return []T{value}, nil
	}
	return nil, errors.New("SHADOW collection must be an object or array")
}

type ShadowIntelItem struct {
	ID          string    `json:"id"`
	SourceID    string    `json:"source_id"`
	SourceName  string    `json:"source_name"`
	Title       string    `json:"title"`
	Summary     string    `json:"summary"`
	URL         string    `json:"url"`
	Domain      string    `json:"domain"`
	PublishedAt time.Time `json:"published_at"`
	CollectedAt time.Time `json:"collected_at"`
	Processed   bool      `json:"processed"`
}

type ShadowRegionAssessment struct {
	RegionID      string           `json:"region_id"`
	RegionName    string           `json:"region_name"`
	Latitude      float64          `json:"latitude"`
	Longitude     float64          `json:"longitude"`
	SecurityScore ShadowPercent    `json:"security_score"`
	ConflictLevel string           `json:"conflict_level"`
	Confidence    ShadowPercent    `json:"confidence"`
	Trend         string           `json:"trend"`
	EvidenceIDs   ShadowStringList `json:"evidence_ids"`
	Assessment    ShadowText       `json:"assessment"`
}

type ShadowForecast struct {
	Sector      string           `json:"sector"`
	Horizon     string           `json:"horizon"`
	Prediction  ShadowText       `json:"prediction"`
	Probability ShadowPercent    `json:"probability"`
	Direction   string           `json:"direction,omitempty"`
	Instruments ShadowStringList `json:"instruments,omitempty"`
	EvidenceIDs ShadowStringList `json:"evidence_ids"`
}

type ShadowMarketPoint struct {
	Symbol     string    `json:"symbol"`
	Name       string    `json:"name"`
	Category   string    `json:"category"`
	Currency   string    `json:"currency"`
	Price      float64   `json:"price"`
	Change24H  float64   `json:"change_24h_percent"`
	ObservedAt time.Time `json:"observed_at"`
	Source     string    `json:"source"`
}

type ShadowConflictLink struct {
	AttackerName      string           `json:"attacker_name"`
	TargetName        string           `json:"target_name"`
	AttackerLatitude  float64          `json:"attacker_latitude"`
	AttackerLongitude float64          `json:"attacker_longitude"`
	TargetLatitude    float64          `json:"target_latitude"`
	TargetLongitude   float64          `json:"target_longitude"`
	Action            string           `json:"action"`
	Confidence        ShadowPercent    `json:"confidence"`
	EvidenceIDs       ShadowStringList `json:"evidence_ids"`
	Assessment        ShadowText       `json:"assessment"`
}

type ShadowReport struct {
	ID               string              `json:"id"`
	Kind             string              `json:"kind"`
	ThreatLevel      string              `json:"threat_level"`
	Summary          ShadowText          `json:"summary"`
	Situation        ShadowText          `json:"situation"`
	CuiBono          ShadowText          `json:"cui_bono"`
	StrategicReality ShadowText          `json:"strategic_reality"`
	Divergences      ShadowText          `json:"divergences,omitempty"`
	ConfirmedVectors ShadowText          `json:"confirmed_vectors,omitempty"`
	Regions          ShadowRegions       `json:"regions"`
	ConflictLinks    ShadowConflictLinks `json:"conflict_links"`
	Forecasts        ShadowForecasts     `json:"forecast_matrix"`
	MarketSnapshot   []ShadowMarketPoint `json:"market_snapshot,omitempty"`
	EvidenceIDs      ShadowStringList    `json:"evidence_ids"`
	ItemsAnalyzed    int                 `json:"items_analyzed"`
	CreatedAt        time.Time           `json:"created_at"`
	ContentSHA256    string              `json:"content_sha256"`
}

type ShadowState struct {
	Sources          []ShadowSource    `json:"sources"`
	Buffer           []ShadowIntelItem `json:"buffer"`
	Reports          []ShadowReport    `json:"reports"`
	SourceCursor     int               `json:"source_cursor"`
	SystemPrompt     string            `json:"system_prompt"`
	PreferredModelID string            `json:"preferred_model_id,omitempty"`
	AutonomyEnabled  bool              `json:"autonomy_enabled"`
	AutonomyModelID  string            `json:"autonomy_model_id,omitempty"`
	LastCollectAt    time.Time         `json:"last_collect_at,omitempty"`
}

type ShadowStatus struct {
	Sources           int       `json:"sources"`
	EnabledSources    int       `json:"enabled_sources"`
	PendingItems      int       `json:"pending_items"`
	ProcessedItems    int       `json:"processed_items"`
	StaleItems        int       `json:"stale_items"`
	Reports           int       `json:"reports"`
	BatchMin          int       `json:"batch_min"`
	BatchMax          int       `json:"batch_max"`
	AnalysisRunning   bool      `json:"analysis_running"`
	CollectionRunning bool      `json:"collection_running"`
	AutonomyEnabled   bool      `json:"autonomy_enabled"`
	PreferredModelID  string    `json:"preferred_model_id,omitempty"`
	AutonomyModelID   string    `json:"autonomy_model_id,omitempty"`
	AnalysisModelID   string    `json:"analysis_model_id,omitempty"`
	AnalysisStarted   time.Time `json:"analysis_started_at,omitempty"`
	LastAnalysisAt    time.Time `json:"last_analysis_at,omitempty"`
	LastAnalysisErr   string    `json:"last_analysis_error,omitempty"`
	LastCollectAt     time.Time `json:"last_collect_at,omitempty"`
	IntakeHours       int       `json:"intake_window_hours"`
	ContextDossiers   int       `json:"context_dossiers"`
}
