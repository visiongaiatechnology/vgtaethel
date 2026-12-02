package osint

// STATUS: DIAMANT VGT SUPREME

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"go-aethel/security"
)

const (
	ShadowBatchMin        = 40
	ShadowBatchMax        = 60
	ShadowIntelMaxAge     = 24 * time.Hour
	ShadowContextDossiers = 3
)

var (
	ErrShadowAnalysisRunning   = errors.New("SHADOW analysis already running")
	ErrShadowCollectionRunning = errors.New("SHADOW collection already running")
)

type ShadowService struct {
	mu    sync.RWMutex
	path  string
	state ShadowState
	// consecutiveAnalysisFailures bounds how often the same unsatisfiable batch is
	// retried. Without it a batch the model cannot answer in an evidence-bound way is
	// re-attempted every autonomy cycle until its items age out of the freshness window,
	// which is up to a day of identical refusals and a pipeline blocked on work that
	// will never succeed.
	consecutiveAnalysisFailures int
	analysisRunning             bool
	collectionRunning           bool
	analysisModelID             string
	analysisStarted             time.Time
	lastAnalysisAt              time.Time
	lastAnalysisErr             string
	// The derived state cache serves the read-only telemetry endpoint. It is a
	// short-lived memo, not a second source of truth: every value is computed from
	// the sealed state and carries its own generated_at age so a cache hit is
	// never presented as a fresh read.
	cacheMu    sync.Mutex
	cacheAt    time.Time
	cacheTTL   time.Duration
	cacheValue ShadowCacheStatus
}

func NewShadowService(path string) *ShadowService {
	service := &ShadowService{path: path}
	if err := service.load(); err != nil {
		service.state = ShadowState{Sources: defaultShadowSources(), SystemPrompt: DefaultShadowSystemPrompt()}
		_ = service.saveLocked()
	}
	return service
}

func (s *ShadowService) load() error {
	data, sealed, err := security.ReadSealedFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return err
		}
		return fmt.Errorf("open SHADOW store: %w", err)
	}
	var state ShadowState
	if err := json.Unmarshal(data, &state); err != nil {
		return errors.New("invalid SHADOW store")
	}
	if len(state.Sources) == 0 {
		state.Sources = defaultShadowSources()
	}
	if strings.TrimSpace(state.SystemPrompt) == "" {
		state.SystemPrompt = DefaultShadowSystemPrompt()
	}
	s.state = state
	if !sealed {
		return s.saveLocked()
	}
	return nil
}

func (s *ShadowService) saveLocked() error {
	data, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	return security.WriteSealedFile(s.path, data)
}

func (s *ShadowService) Snapshot() ShadowState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, _ := json.Marshal(s.state)
	var result ShadowState
	_ = json.Unmarshal(data, &result)
	return result
}

func (s *ShadowService) Status() ShadowStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	status := ShadowStatus{
		Sources: len(s.state.Sources), Reports: len(s.state.Reports), BatchMin: ShadowBatchMin, BatchMax: ShadowBatchMax,
		AnalysisRunning: s.analysisRunning, CollectionRunning: s.collectionRunning, AutonomyEnabled: s.state.AutonomyEnabled,
		PreferredModelID: s.state.PreferredModelID, AutonomyModelID: s.state.AutonomyModelID,
		AnalysisModelID: s.analysisModelID, AnalysisStarted: s.analysisStarted, LastAnalysisAt: s.lastAnalysisAt,
		LastAnalysisErr: s.lastAnalysisErr, LastCollectAt: s.state.LastCollectAt, IntakeHours: int(ShadowIntelMaxAge / time.Hour),
	}
	now := time.Now().UTC()
	for _, source := range s.state.Sources {
		if source.Enabled {
			status.EnabledSources++
		}
	}
	for _, item := range s.state.Buffer {
		if item.Processed {
			status.ProcessedItems++
		} else if !isFreshShadowItem(item, now) {
			status.StaleItems++
		} else {
			status.PendingItems++
		}
	}
	status.ContextDossiers = min(ShadowContextDossiers, len(s.state.Reports))
	return status
}

func isFreshShadowTimestamp(timestamp, now time.Time) bool {
	if timestamp.IsZero() || now.IsZero() {
		return false
	}
	timestamp, now = timestamp.UTC(), now.UTC()
	return !timestamp.Before(now.Add(-ShadowIntelMaxAge)) && !timestamp.After(now.Add(10*time.Minute))
}

func isFreshShadowItem(item ShadowIntelItem, now time.Time) bool {
	timestamp := item.PublishedAt
	if timestamp.IsZero() {
		timestamp = item.CollectedAt
	}
	return isFreshShadowTimestamp(timestamp, now)
}

func (s *ShadowService) SetAutonomy(enabled bool, modelID string) error {
	modelID = strings.TrimSpace(modelID)
	if enabled && !validShadowModelID(modelID) {
		return errors.New("invalid SHADOW autonomy model")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	previousEnabled, previousModel, previousPref := s.state.AutonomyEnabled, s.state.AutonomyModelID, s.state.PreferredModelID
	s.state.AutonomyEnabled = enabled
	if modelID != "" {
		s.state.AutonomyModelID = modelID
		s.state.PreferredModelID = modelID
	}
	if err := s.saveLocked(); err != nil {
		s.state.AutonomyEnabled, s.state.AutonomyModelID, s.state.PreferredModelID = previousEnabled, previousModel, previousPref
		return err
	}
	return nil
}

func (s *ShadowService) SetPreferredModel(modelID string) error {
	modelID = strings.TrimSpace(modelID)
	if modelID != "" && !validShadowModelID(modelID) {
		return errors.New("invalid SHADOW analysis model")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	previousPref := s.state.PreferredModelID
	previousAuto := s.state.AutonomyModelID
	s.state.PreferredModelID = modelID
	if modelID != "" {
		s.state.AutonomyModelID = modelID
	}
	if err := s.saveLocked(); err != nil {
		s.state.PreferredModelID = previousPref
		s.state.AutonomyModelID = previousAuto
		return err
	}
	return nil
}

func (s *ShadowService) PreferredModel() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if strings.TrimSpace(s.state.PreferredModelID) != "" {
		return s.state.PreferredModelID
	}
	return s.state.AutonomyModelID
}

func (s *ShadowService) Autonomy() (bool, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.AutonomyEnabled, s.state.AutonomyModelID
}

func validShadowModelID(modelID string) bool {
	if modelID == "" || len(modelID) > 256 {
		return false
	}
	for _, char := range modelID {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || strings.ContainsRune("/._:-", char) {
			continue
		}
		return false
	}
	return true
}

func (s *ShadowService) UpsertSource(source ShadowSource) error {
	source.Name = strings.TrimSpace(source.Name)
	source.URL = strings.TrimSpace(source.URL)
	source.Type = strings.ToLower(strings.TrimSpace(source.Type))
	source.Domain = strings.ToLower(strings.TrimSpace(source.Domain))
	if source.Name == "" || len([]rune(source.Name)) > 120 || len(source.URL) > 2048 {
		return errors.New("invalid SHADOW source")
	}
	if source.Type != "rss" && source.Type != "telegram" && source.Type != "web" {
		return errors.New("unsupported SHADOW source type")
	}
	if source.Type == "telegram" {
		if _, err := normalizeTelegramPublicURL(source.URL); err != nil {
			return err
		}
	} else if err := ValidatePublicCollectorURL(source.URL); err != nil {
		return err
	}
	if source.Priority < 1 || source.Priority > 5 {
		source.Priority = 3
	}
	if source.ID == "" {
		source.ID = shadowSourceID(source.Name, source.URL)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.state.Sources {
		if s.state.Sources[index].ID == source.ID {
			source.LastState, source.LastError, source.LastFetch = s.state.Sources[index].LastState, s.state.Sources[index].LastError, s.state.Sources[index].LastFetch
			s.state.Sources[index] = source
			return s.saveLocked()
		}
	}
	s.state.Sources = append(s.state.Sources, source)
	return s.saveLocked()
}

func (s *ShadowService) DeleteSource(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.state.Sources {
		if s.state.Sources[index].ID == id {
			s.state.Sources = append(s.state.Sources[:index], s.state.Sources[index+1:]...)
			return s.saveLocked()
		}
	}
	return errors.New("SHADOW source not found")
}

func (s *ShadowService) SetSystemPrompt(prompt string) error {
	prompt = strings.TrimSpace(prompt)
	if len([]rune(prompt)) < 200 || len([]rune(prompt)) > 20000 {
		return errors.New("SHADOW doctrine length outside boundary")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.SystemPrompt = prompt
	return s.saveLocked()
}

func (s *ShadowService) AnalysisPrompt() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.SystemPrompt + "\n\n" + MandatoryShadowV3Contract()
}
