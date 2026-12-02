package intelligence

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"go-aethel/security"
)

var SharedIntelStore *Store

const CurrentStoreSchemaVersion = 4

// StoreState represents the persistent state of the intelligence core
type StoreState struct {
	SchemaVersion                 int                            `json:"schema_version"`
	Revision                      uint64                         `json:"revision"`
	Sources                       []Source                       `json:"sources"`
	Documents                     []SourceDocument               `json:"documents"`
	Passages                      []Passage                      `json:"passages"`
	Observations                  []Observation                  `json:"observations"`
	Events                        []Event                        `json:"events"`
	Claims                        []Claim                        `json:"claims"`
	SourceLineage                 []SourceLineage                `json:"source_lineage"`
	Hypotheses                    []Hypothesis                   `json:"hypotheses"`
	InformationGaps               []InformationGap               `json:"information_gaps"`
	CollectionPlans               []CollectionPlan               `json:"collection_plans"`
	ResolvedEntities              []ResolvedEntity               `json:"resolved_entities"`
	ResolutionCandidates          []EntityResolutionCandidate    `json:"resolution_candidates"`
	ResolutionDecisions           []EntityResolutionDecision     `json:"resolution_decisions"`
	EntityVersions                []EntityVersion                `json:"entity_versions"`
	HypothesisEvidenceAssessments []HypothesisEvidenceAssessment `json:"hypothesis_evidence_assessments"`
	SavedSearches                 []SavedSearchMonitor           `json:"saved_searches"`
	SearchAlerts                  []SearchMonitorAlert           `json:"search_alerts"`
	ImageFingerprints             []ImageFingerprint             `json:"image_fingerprints"`
	ImportedDocuments             []ImportedDocument             `json:"imported_documents"`
	WebsiteMonitors               []WebsiteMonitor               `json:"website_monitors"`
	WebsiteChanges                []WebsiteChange                `json:"website_changes"`
	CustodyEvents                 []CustodyEvent                 `json:"custody_events"`
	Migrations                    map[string]time.Time           `json:"migrations,omitempty"`
	Evaluation                    NeuralCoreEvaluation           `json:"evaluation,omitempty"`
	Assessments                   []Assessment                   `json:"assessments"`
	Evidence                      []Evidence                     `json:"evidence"`
	Cases                         []Case                         `json:"cases"`
	RiskScores                    map[string]RiskScore           `json:"risk_scores"`
	Alerts                        []Alert                        `json:"alerts"`
	AlertRules                    []AlertRule                    `json:"alert_rules"`
	Watchlists                    []Watchlist                    `json:"watchlists"`
	Audits                        []AuditEvent                   `json:"audits"`
	AgentActions                  []AgentAction                  `json:"agent_actions"`
	Briefings                     []Briefing                     `json:"briefings"`
	Personal                      PersonalContext                `json:"personal_context,omitempty"`
	Identity                      IdentityProfile                `json:"identity,omitempty"`
}

// Store coordinates the data ingestion, geofencing, and risk scoring pipelines
type Store struct {
	mu       sync.RWMutex
	path     string
	state    StoreState
	regions  *RegionEngine
	scoring  *ScoringEngine
	bus      *EventBus
	index    *encryptedSearchIndex
	semantic *localSemanticIndex
	vault    *EvidenceVault
	signer   *evidenceExportSigner
	setupErr error
	// observationIDs indexes the raw observation layer by ID. Ingest is the hot
	// path of a continuously refreshing OSINT engine, and a linear duplicate scan
	// there made the cost of one item proportional to the whole accumulated
	// history. The index is rebuilt on load and maintained on append.
	observationIDs map[string]struct{}
}

// maxCorroborationScan bounds the recency scans behind multi-source
// corroboration. They walk the observation and event history newest-first; the
// bound keeps ingest cost independent of the installation's age while still
// covering far more than any real recency window.
const maxCorroborationScan = 2000

// maxAssessmentEvidence bounds the evidence pointers carried by one assessment.
// Every corroborating duplicate used to append another ID, so a story that kept
// reappearing grew that slice — and the persisted store — without limit. The
// evidence records themselves are never discarded here; only the reference list
// on the assessment is bounded.
const maxAssessmentEvidence = 64

// ensureObservationIndexLocked guarantees the index exists. The caller must hold
// the write lock. It is rebuilt lazily so a store that was constructed without a
// load, or loaded from a state written by an older build, still behaves.
func (s *Store) ensureObservationIndexLocked() {
	if s.observationIDs != nil {
		return
	}
	s.observationIDs = make(map[string]struct{}, len(s.state.Observations))
	for _, observation := range s.state.Observations {
		s.observationIDs[observation.ID] = struct{}{}
	}
}

func (s *Store) hasObservationLocked(id string) bool {
	s.ensureObservationIndexLocked()
	_, exists := s.observationIDs[id]
	return exists
}

func (s *Store) indexObservationLocked(id string) {
	s.ensureObservationIndexLocked()
	s.observationIDs[id] = struct{}{}
}

func NewStore(path string, bus *EventBus) *Store {
	s := &Store{
		path:    path,
		bus:     bus,
		regions: GetDefaultRegionEngine(),
		scoring: NewScoringEngine(0.02),
		state: StoreState{
			SchemaVersion:                 CurrentStoreSchemaVersion,
			Sources:                       []Source{},
			Documents:                     []SourceDocument{},
			Passages:                      []Passage{},
			Observations:                  []Observation{},
			Events:                        []Event{},
			Claims:                        []Claim{},
			SourceLineage:                 []SourceLineage{},
			Hypotheses:                    []Hypothesis{},
			InformationGaps:               []InformationGap{},
			CollectionPlans:               []CollectionPlan{},
			ResolvedEntities:              []ResolvedEntity{},
			ResolutionCandidates:          []EntityResolutionCandidate{},
			ResolutionDecisions:           []EntityResolutionDecision{},
			EntityVersions:                []EntityVersion{},
			HypothesisEvidenceAssessments: []HypothesisEvidenceAssessment{},
			SavedSearches:                 []SavedSearchMonitor{},
			SearchAlerts:                  []SearchMonitorAlert{},
			ImageFingerprints:             []ImageFingerprint{},
			ImportedDocuments:             []ImportedDocument{},
			WebsiteMonitors:               []WebsiteMonitor{},
			WebsiteChanges:                []WebsiteChange{},
			CustodyEvents:                 []CustodyEvent{},
			Migrations:                    make(map[string]time.Time),
			RiskScores:                    make(map[string]RiskScore),
			Alerts:                        []Alert{},
			AlertRules:                    []AlertRule{},
			Watchlists:                    []Watchlist{},
			Audits:                        []AuditEvent{},
			Assessments:                   []Assessment{},
			Evidence:                      []Evidence{},
			AgentActions:                  []AgentAction{},
			Briefings:                     []Briefing{},
			Personal:                      PersonalContext{LastUpdated: time.Now().UTC()},
			Identity:                      defaultIdentity(),
		},
	}
	s.load()
	if vault, err := NewEvidenceVault(path + ".evidence-vault"); err != nil {
		s.setupErr = fmt.Errorf("initialize evidence vault: %w", err)
	} else {
		s.vault = vault
	}
	if signer, err := newEvidenceExportSigner(path + ".export-signing.key"); err != nil {
		s.setupErr = errorsJoin(s.setupErr, fmt.Errorf("initialize evidence export signer: %w", err))
	} else {
		s.signer = signer
	}
	s.semantic = newLocalSemanticIndex()
	if index, err := newEncryptedSearchIndex(path); err == nil {
		s.index = index
		_ = s.index.sync(s.state)
	}
	return s
}

func (s *Store) load() {
	if raw, sealed, err := security.ReadSealedFile(s.path); err == nil {
		var loaded StoreState
		if json.Unmarshal(raw, &loaded) == nil {
			s.state = loaded
			migrated := migrateStoreState(&s.state)
			if s.state.RiskScores == nil {
				s.state.RiskScores = make(map[string]RiskScore)
			}
			if s.state.Alerts == nil {
				s.state.Alerts = []Alert{}
			}
			if s.state.AlertRules == nil {
				s.state.AlertRules = []AlertRule{}
			}
			if s.state.Watchlists == nil {
				s.state.Watchlists = []Watchlist{}
			}
			if s.state.Audits == nil {
				s.state.Audits = []AuditEvent{}
			}
			if s.state.Assessments == nil {
				s.state.Assessments = []Assessment{}
			}
			if s.state.Evidence == nil {
				s.state.Evidence = []Evidence{}
			}
			if s.state.AgentActions == nil {
				s.state.AgentActions = []AgentAction{}
			}
			if s.state.Briefings == nil {
				s.state.Briefings = []Briefing{}
			}
			if s.state.Identity.Name == "" {
				s.state.Identity = defaultIdentity()
			}
			if migrated || !sealed {
				_ = s.save()
			}
		}
	}
}

func (s *Store) save() error {
	next := s.state
	next.Revision = s.state.Revision + 1
	raw, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := appendStateJournal(s.path, next.Revision, raw); err != nil {
		return err
	}
	if err := security.WriteSealedFile(s.path, raw); err != nil {
		return err
	}
	s.state.Revision = next.Revision
	return nil
}

func (s *Store) VerifyStateJournal() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	return VerifyStateJournal(s.path, s.state.Revision, raw)
}

// publish emits a typed bus message if a bus is configured (non-blocking).
func (s *Store) publish(eventType, subjectID string, payload any) {
	if s.bus == nil {
		return
	}
	s.bus.PublishEvent(eventType, subjectID, payload)
}

func defaultIdentity() IdentityProfile {
	return IdentityProfile{
		Name:            "AETHEL",
		Version:         "intelligence-kernel-v1",
		LastUpdated:     time.Now().UTC(),
		CapabilityNotes: []string{"rss-ingest", "region-match", "risk-scoring", "explain-score", "briefings", "alerts", "personal-impact", "proactive-loop", "evidence-promote", "case-graph", "reid-dual-control", "corroboration", "agent-action-audit", "connectors-registry", "connector-fetch", "run-engine-audit"},
		DiagnosticsNote: "local-first; no claimed consciousness",
	}
}

func appendPending(ids []string, id string, max int) []string {
	for _, existing := range ids {
		if existing == id {
			return ids
		}
	}
	ids = append(ids, id)
	if max > 0 && len(ids) > max {
		ids = ids[len(ids)-max:]
	}
	return ids
}

// GetSnapshot returns a read-only copy of the state
func (s *Store) GetSnapshot() StoreState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}
