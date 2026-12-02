// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/relations/relations_engine.go
// Purpose: Typed, evidence-tied relations between Sphere objects.
//
// Before this package a Sphere object could only carry scalar id lists
// (`LinkedIDs`, `LinkedTripID`, `LinkedPlanID`). Those cannot express what a link
// means, who asserts it, or which evidence supports it, so provenance across apps was
// impossible to store or audit. A relation is now a first-class Sphere object of type
// "relation": it inherits the object store's persistence, revisions and tombstones, and
// both endpoints are verified to exist (and not be tombstoned) at creation time.

package relations

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"go-aethel/sphere"
)

const (
	// MaxNoteRunes bounds the human explanation on one relation.
	MaxNoteRunes = 2000
	// MaxEvidenceIDs bounds how many evidence references one relation may carry.
	MaxEvidenceIDs = 32
	maxIDLength    = 200
)

// RelationTypes is the closed vocabulary of edge meanings. A free-form type would make
// the graph impossible to query or reason about, so unknown types are refused rather
// than stored.
var RelationTypes = []string{
	"supports",
	"contradicts",
	"derived_from",
	"depends_on",
	"cites",
	"mentions",
	"relates_to",
	"supersedes",
}

var relationTypeSet = func() map[string]bool {
	set := make(map[string]bool, len(RelationTypes))
	for _, relationType := range RelationTypes {
		set[relationType] = true
	}
	return set
}()

// IsValidRelationType reports whether value is part of the documented vocabulary.
func IsValidRelationType(value string) bool {
	return relationTypeSet[strings.ToLower(strings.TrimSpace(value))]
}

// ListFilter selects relations. Zero values mean "no filter"; ObjectID matches either
// endpoint, which is what an object detail view needs.
type ListFilter struct {
	FromID   string
	ToID     string
	Type     string
	ObjectID string
}

// Engine persists relations in the canonical Sphere object store.
type Engine struct {
	store *sphere.ObjectStore
}

// NewEngine returns an engine over store. A nil store is refused at call time rather
// than panicking later.
func NewEngine(store *sphere.ObjectStore) *Engine {
	return &Engine{store: store}
}

func (e *Engine) storeReady() error {
	if e == nil {
		return errors.New("relations: engine is not initialised")
	}
	if e.store == nil {
		return errors.New("relations: object store is not initialised")
	}
	return nil
}

// Create validates and stores a relation between two existing objects.
//
// An exact duplicate (same endpoints, type, provenance, evidence, confidence and note)
// is idempotent: the stored relation is returned instead of a second copy. Two
// assertions of the same type with different evidence are different relations and are
// both kept.
func (e *Engine) Create(relation *sphere.RelationObject) (*sphere.RelationObject, error) {
	if err := e.storeReady(); err != nil {
		return nil, err
	}
	if relation == nil {
		return nil, errors.New("relations: relation cannot be nil")
	}

	fromID := strings.TrimSpace(relation.FromID)
	toID := strings.TrimSpace(relation.ToID)
	relationType := strings.ToLower(strings.TrimSpace(relation.Type))
	if fromID == "" || toID == "" {
		return nil, errors.New("relations: from_id and to_id are required")
	}
	if fromID == toID {
		return nil, errors.New("relations: an object cannot relate to itself")
	}
	if len(fromID) > maxIDLength || len(toID) > maxIDLength {
		return nil, errors.New("relations: endpoint id is too long")
	}
	if !IsValidRelationType(relationType) {
		return nil, fmt.Errorf("relations: unknown relation type %q", relationType)
	}
	if utf8.RuneCountInString(relation.Note) > MaxNoteRunes {
		return nil, fmt.Errorf("relations: note exceeds %d characters", MaxNoteRunes)
	}

	fromObject, exists := e.store.Get(fromID)
	if !exists {
		return nil, fmt.Errorf("relations: from object %q not found", fromID)
	}
	toObject, exists := e.store.Get(toID)
	if !exists {
		return nil, fmt.Errorf("relations: to object %q not found", toID)
	}

	provenance := strings.TrimSpace(relation.Provenance)
	if provenance == "" {
		provenance = "operator"
	}
	confidence := strings.TrimSpace(relation.Confidence)
	if confidence == "" {
		// A relation is not an assessment; empty is unassessed, never a guessed level.
		confidence = sphere.ConfidenceUnassessed
	}
	evidenceIDs, err := normalizeEvidenceIDs(relation.EvidenceIDs)
	if err != nil {
		return nil, err
	}
	// Evidence must name a live object: an edge that claims support from a non-existent or
	// withdrawn object is an unverifiable claim, and "evidence-tied" must mean something.
	for _, evidenceID := range evidenceIDs {
		evidence, exists := e.store.Get(evidenceID)
		if !exists || evidence == nil {
			return nil, fmt.Errorf("relations: evidence object %q not found", evidenceID)
		}
	}

	candidate := sphere.RelationObject{
		FromID:      fromID,
		ToID:        toID,
		Type:        relationType,
		Provenance:  provenance,
		EvidenceIDs: evidenceIDs,
		Confidence:  confidence,
		Note:        strings.TrimSpace(relation.Note),
	}
	if existing, found := e.findDuplicate(candidate); found {
		return existing, nil
	}

	now := time.Now().UTC()
	candidate.ID = sphere.GenerateID("REL")
	candidate.CreatedAt = now
	candidate.UpdatedAt = now
	data, err := json.Marshal(candidate)
	if err != nil {
		return nil, fmt.Errorf("relations: relation could not be serialised: %w", err)
	}

	desktop := fromObject.Desktop
	if desktop == "" {
		desktop = sphere.DesktopWork
	}
	object := &sphere.SphereObject{
		ID:        candidate.ID,
		Type:      sphere.TypeRelation,
		Title:     relationTitle(fromObject.Title, toObject.Title, relationType),
		Summary:   relationSummary(candidate, fromObject.Title, toObject.Title),
		Desktop:   desktop,
		Tags:      []string{"relation", relationType},
		Data:      data,
		CreatedAt: now,
		UpdatedAt: now,
		SourceApp: provenance,
	}
	if err := e.store.Put(object); err != nil {
		return nil, fmt.Errorf("relations: relation could not be stored: %w", err)
	}
	return &candidate, nil
}

// Get returns one relation. Objects of another type are refused: the id must not be a
// way to read arbitrary stored objects through this engine.
func (e *Engine) Get(id string) (*sphere.RelationObject, error) {
	if err := e.storeReady(); err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("relations: id is required")
	}
	object, exists := e.store.Get(id)
	if !exists || object.Type != sphere.TypeRelation {
		return nil, fmt.Errorf("relations: relation %q not found", id)
	}
	var relation sphere.RelationObject
	if err := json.Unmarshal(object.Data, &relation); err != nil {
		return nil, fmt.Errorf("relations: stored relation is not readable: %w", err)
	}
	return &relation, nil
}

// List returns the live relations matching filter, newest first.
func (e *Engine) List(filter ListFilter) ([]*sphere.RelationObject, error) {
	if err := e.storeReady(); err != nil {
		return nil, err
	}
	fromID := strings.TrimSpace(filter.FromID)
	toID := strings.TrimSpace(filter.ToID)
	objectID := strings.TrimSpace(filter.ObjectID)
	relationType := strings.ToLower(strings.TrimSpace(filter.Type))
	if relationType != "" && !IsValidRelationType(relationType) {
		return nil, fmt.Errorf("relations: unknown relation type %q", relationType)
	}

	objects := e.store.List(sphere.TypeRelation, "", "")
	relations := make([]*sphere.RelationObject, 0, len(objects))
	for _, object := range objects {
		var relation sphere.RelationObject
		if err := json.Unmarshal(object.Data, &relation); err != nil {
			// One unreadable record must not hide every other relation.
			continue
		}
		if fromID != "" && relation.FromID != fromID {
			continue
		}
		if toID != "" && relation.ToID != toID {
			continue
		}
		if relationType != "" && relation.Type != relationType {
			continue
		}
		if objectID != "" && relation.FromID != objectID && relation.ToID != objectID {
			continue
		}
		relations = append(relations, &relation)
	}
	// Newest first: a relation detail view shows the latest assertion at the top.
	sort.SliceStable(relations, func(left, right int) bool {
		return relations[left].CreatedAt.After(relations[right].CreatedAt)
	})
	return relations, nil
}

// Delete tombstones a relation. It refuses an id that is not a relation, so this path
// cannot withdraw a document, trip or note by passing its id.
func (e *Engine) Delete(id string) error {
	if err := e.storeReady(); err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("relations: id is required")
	}
	object, exists := e.store.Get(id)
	if !exists || object.Type != sphere.TypeRelation {
		return fmt.Errorf("relations: relation %q not found", id)
	}
	deleted, err := e.store.Delete(id)
	if err != nil {
		return fmt.Errorf("relations: relation could not be deleted: %w", err)
	}
	if !deleted {
		return fmt.Errorf("relations: relation %q not found", id)
	}
	return nil
}

// findDuplicate returns the stored relation identical to candidate, if one exists.
func (e *Engine) findDuplicate(candidate sphere.RelationObject) (*sphere.RelationObject, bool) {
	objects := e.store.List(sphere.TypeRelation, "", "")
	for _, object := range objects {
		var relation sphere.RelationObject
		if err := json.Unmarshal(object.Data, &relation); err != nil {
			continue
		}
		if relation.FromID != candidate.FromID || relation.ToID != candidate.ToID ||
			relation.Type != candidate.Type || relation.Provenance != candidate.Provenance ||
			relation.Confidence != candidate.Confidence || relation.Note != candidate.Note {
			continue
		}
		if !sameStrings(relation.EvidenceIDs, candidate.EvidenceIDs) {
			continue
		}
		return &relation, true
	}
	return nil, false
}

func normalizeEvidenceIDs(values []string) ([]string, error) {
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if len(trimmed) > maxIDLength {
			return nil, errors.New("relations: evidence id is too long")
		}
		if !seen[trimmed] {
			seen[trimmed] = true
			result = append(result, trimmed)
		}
	}
	if len(result) > MaxEvidenceIDs {
		return nil, fmt.Errorf("relations: more than %d evidence ids", MaxEvidenceIDs)
	}
	if len(result) == 0 {
		return nil, nil
	}
	return result, nil
}

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func relationTitle(fromTitle, toTitle, relationType string) string {
	title := fmt.Sprintf("%s → %s[%s]", truncateRunes(strings.TrimSpace(fromTitle), 120), truncateRunes(strings.TrimSpace(toTitle), 120), relationType)
	return truncateRunes(title, 300)
}

func relationSummary(relation sphere.RelationObject, fromTitle, toTitle string) string {
	base := fmt.Sprintf("%s → %s · %s", truncateRunes(fromTitle, 60), truncateRunes(toTitle, 60), relation.Type)
	if relation.Note != "" {
		base += " · " + truncateRunes(relation.Note, 140)
	}
	return base
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}
