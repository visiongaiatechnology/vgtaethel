package intelligence

// STATUS: PLATIN
// Local-first Intelligence Core. It deliberately stores no raw personal identifiers:
// entities are case-scoped HMAC aliases and evidence is immutable after sealing.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// pseudonymEntity creates a stable, case-scoped pseudonym (GaiasEye-style HMAC).
// Never reveals real identifiers across cases. Used for persons and sensitive entities.
func pseudonymEntity(caseSecret []byte, normalized string) string {
	if len(caseSecret) == 0 {
		return ""
	}
	normalized = strings.TrimSpace(strings.ToLower(normalized))
	mac := hmac.New(sha256.New, caseSecret)
	mac.Write([]byte(normalized))
	sum := mac.Sum(nil)
	return "GX-PER-" + strings.ToUpper(hex.EncodeToString(sum[:12]))
}

type IntelligenceEvent struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Summary   string  `json:"summary"`
	Source    string  `json:"source"`
	SourceURL string  `json:"source_url,omitempty"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Severity  string  `json:"severity"`
	// Confidence is an assessment in 0..100. 0 means "not assessed" and must not be
	// rendered as "0 %" or replaced with a default; the UI shows NICHT BEWERTET.
	Confidence int       `json:"confidence"`
	ObservedAt time.Time `json:"observed_at"`
	Status     string    `json:"status"`
}

type IntelligenceEvidence struct {
	ID               string    `json:"id"`
	CaseID           string    `json:"case_id"`
	Source           string    `json:"source"`
	URL              string    `json:"url,omitempty"`
	Excerpt          string    `json:"excerpt"`
	SHA256           string    `json:"sha256"`
	CollectedAt      time.Time `json:"collected_at"`
	Sealed           bool      `json:"sealed"`
	ValidatedBy      string    `json:"validated_by,omitempty"`
	ValidationStatus string    `json:"validation_status"`
	SourceEventID    string    `json:"source_event_id,omitempty"` // promote provenance (Shared/Root event id)
}

type IntelligenceEntity struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	// 0..100; 0 = not assessed (never fabricate a value for an entity the operator added).
	Confidence int `json:"confidence"`
}

type IntelligenceRelation struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Type       string `json:"type"`
	EvidenceID string `json:"evidence_id"`
	// 0..100; 0 = not assessed.
	Confidence int `json:"confidence"`
}

type IntelligenceCase struct {
	ID             string                    `json:"id"`
	Title          string                    `json:"title"`
	Purpose        string                    `json:"purpose"`
	Classification string                    `json:"classification"`
	Status         string                    `json:"status"`
	CreatedAt      time.Time                 `json:"created_at"`
	Evidence       []IntelligenceEvidence    `json:"evidence"`
	Entities       []IntelligenceEntity      `json:"entities"`
	Relations      []IntelligenceRelation    `json:"relations"`
	Audit          []IntelligenceAuditEntry  `json:"audit"`
	ReIDRequests   []IntelligenceReIDRequest `json:"reid_requests,omitempty"`
}

// IntelligenceReIDRequest is a dual-approval, time-bounded unlock request.
// Raw PII is never stored — unlock only expands case-scoped alias metadata visibility.
type IntelligenceReIDRequest struct {
	ID             string    `json:"id"`
	Purpose        string    `json:"purpose"`
	RequestedBy    string    `json:"requested_by"`
	FirstApprover  string    `json:"first_approver,omitempty"`
	SecondApprover string    `json:"second_approver,omitempty"`
	RequestedAt    time.Time `json:"requested_at"`
	ExpiresAt      time.Time `json:"expires_at"`
	Status         string    `json:"status"` // requested | approved_once | unlocked | expired | denied
	Unlocked       bool      `json:"unlocked"`
}

type IntelligenceAuditEntry struct {
	At     time.Time `json:"at"`
	Action string    `json:"action"`
	Actor  string    `json:"actor"`
	Detail string    `json:"detail"`
}

type IntelligenceCorrelation struct {
	EventIDs []string `json:"event_ids"`
	Label    string   `json:"label"`
	Strength int      `json:"strength"`
	Reason   string   `json:"reason"`
}

type IntelligenceAlert struct {
	EventID    string    `json:"event_id"`
	Title      string    `json:"title"`
	Severity   string    `json:"severity"`
	Confidence int       `json:"confidence"`
	Reason     string    `json:"reason"`
	ObservedAt time.Time `json:"observed_at"`
}

var ErrDuplicateObservation = errors.New("observation already exists")

type NeuralCoreEvaluation struct {
	WorldState  string    `json:"world_state"`
	LocalState  string    `json:"local_state"`
	LastUpdated time.Time `json:"last_updated"`
}

type intelligenceState struct {
	Events     []IntelligenceEvent  `json:"events"`
	Cases      []IntelligenceCase   `json:"cases"`
	Revision   uint64               `json:"revision"`
	Evaluation NeuralCoreEvaluation `json:"evaluation"`
}

type IntelligenceStore struct {
	mu        sync.RWMutex
	path      string
	data      intelligenceState
	bus       *IntelligenceBus
	canonical *Store

	ChatEvaluator func(systemPrompt, userPrompt string) (string, error)
}

var intelligenceSequence uint64

func NewIntelligenceStore(path string) *IntelligenceStore {
	s := &IntelligenceStore{path: path, bus: NewIntelligenceBus()}
	_ = os.MkdirAll(filepath.Dir(path), 0700)
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &s.data)
	}
	if s.data.Events == nil {
		s.data.Events = []IntelligenceEvent{}
	}
	if s.data.Cases == nil {
		s.data.Cases = []IntelligenceCase{}
	}
	return s
}

// NewCanonicalIntelligenceAdapter retains the public compatibility surface
// while delegating every production intelligence mutation to one Store.
func NewCanonicalIntelligenceAdapter(canonical *Store) *IntelligenceStore {
	return &IntelligenceStore{canonical: canonical, bus: NewIntelligenceBus(), data: intelligenceState{Events: []IntelligenceEvent{}, Cases: []IntelligenceCase{}}}
}

func (s *IntelligenceStore) commitLocked(kind, subject string) error {
	err := s.saveLocked()
	if err == nil && s.bus != nil {
		s.bus.Publish(IntelligenceBusEvent{Type: kind, SubjectID: subject, Revision: s.data.Revision, At: time.Now().UTC()})
	}
	return err
}

func (s *IntelligenceStore) saveLocked() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".intel-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(raw)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, s.path)
}

func intelID(prefix string) string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		// A non-secret identifier must remain collision-resistant even if the OS RNG is temporarily unavailable.
		sum := sha256.Sum256([]byte(time.Now().UTC().Format(time.RFC3339Nano) + ":" + strconv.FormatUint(atomic.AddUint64(&intelligenceSequence, 1), 10)))
		copy(buf, sum[:len(buf)])
	}
	return prefix + "_" + hex.EncodeToString(buf)
}

func (s *IntelligenceStore) Snapshot() intelligenceState {
	if s.canonical != nil {
		s.mu.RLock()
		evaluation := s.data.Evaluation
		s.mu.RUnlock()
		return canonicalCompatibilitySnapshot(s.canonical.GetSnapshot(), evaluation)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.data
	return out
}
