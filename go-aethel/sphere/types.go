// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/types.go
// Purpose: Universal Sphere Object Model definitions, data contracts, and validation

package sphere

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ObjectType defines the universal taxonomy of Sphere entities.
type ObjectType string

const (
	TypeDocument     ObjectType = "document"
	TypeTrip         ObjectType = "trip"
	TypePlan         ObjectType = "plan"
	TypeTask         ObjectType = "task"
	TypeProject      ObjectType = "project"
	TypeResearchItem ObjectType = "research_item"
	TypePlace        ObjectType = "place"
	TypePerson       ObjectType = "person"
	TypeSource       ObjectType = "source"
	TypeEvent        ObjectType = "event"
	TypeAlert        ObjectType = "alert"
	TypeFile         ObjectType = "file"
	TypeBooking      ObjectType = "booking"
	TypeConversation ObjectType = "conversation"
	TypeRun          ObjectType = "run"
	// TypeNote is the Scratch Notes app's entity. It lives in the same store as every
	// other Sphere object so it survives a browser-profile reset and is visible to
	// /v1/sphere/search; the old implementation kept it in localStorage only.
	TypeNote ObjectType = "note"
	// TypeRelation is an evidence-tied edge between two Sphere objects. A relation is
	// itself a first-class object so it gets the same persistence, revision and tombstone
	// semantics as the nodes it connects.
	TypeRelation ObjectType = "relation"
	// TypeAttachment is metadata for one binary blob owned by another Sphere object.
	TypeAttachment ObjectType = "attachment"
)

// VirtualDesktop represents one of the isolated virtual desktop environments in Sphere.
type VirtualDesktop string

const (
	DesktopPersonal VirtualDesktop = "PERSONAL"
	DesktopWork     VirtualDesktop = "WORK"
	DesktopResearch VirtualDesktop = "RESEARCH"
	DesktopTravel   VirtualDesktop = "TRAVEL"
	DesktopProject  VirtualDesktop = "PROJECT"
	DesktopIncident VirtualDesktop = "INCIDENT"
)

// SphereObjectSchemaVersion is the shape every newly written object carries.
//
// It exists so a later format change can find the objects written before it and migrate
// them. Without a version on the record, loadFromDisk unmarshals old data straight into the
// current struct, and a renamed or repurposed field is then read as if it had always meant
// the new thing — silently, and only for the objects that predate the change.
const SphereObjectSchemaVersion = 1

// SphereObject is the universal container for any first-class Sphere entity.
type SphereObject struct {
	ID            string                 `json:"id"`
	SchemaVersion int                    `json:"schema_version"`
	Type          ObjectType             `json:"type"`
	Title         string                 `json:"title"`
	Summary       string                 `json:"summary,omitempty"`
	Desktop       VirtualDesktop         `json:"desktop,omitempty"`
	Tags          []string               `json:"tags,omitempty"`
	Metadata      map[string]interface{} `json:"metadata,omitempty"`
	Data          json.RawMessage        `json:"data"`
	CreatedAt     time.Time              `json:"created_at"`
	UpdatedAt     time.Time              `json:"updated_at"`
	Version       int                    `json:"version"`
	// DeletedAt is the tombstone. A non-nil value means the object is retained but
	// withdrawn: Get and List report it as absent, Restore brings it back, and Purge is
	// the only operation that removes it. A reference to a deleted object can therefore
	// still be resolved for audit instead of dangling.
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
	LinkedIDs []string   `json:"linked_ids,omitempty"`
	SourceApp string     `json:"source_app,omitempty"`
}

func (o *SphereObject) Validate() error {
	if strings.TrimSpace(o.ID) == "" {
		return errors.New("sphere object ID cannot be empty")
	}
	if strings.TrimSpace(string(o.Type)) == "" {
		return errors.New("sphere object type cannot be empty")
	}
	if strings.TrimSpace(o.Title) == "" {
		return errors.New("sphere object title cannot be empty")
	}
	if len(o.Title) > 300 {
		return errors.New("sphere object title exceeds 300 characters")
	}
	return nil
}

// DocumentObject models rich documents with versioning and track changes in VGT Writer 2.0.
type DocumentObject struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	ContentHTML string `json:"content_html"`
	ContentMD   string `json:"content_md,omitempty"`
	WordCount   int    `json:"word_count"`
	CharCount   int    `json:"char_count"`
	ReadTimeMin int    `json:"read_time_min"`
	// Outline is the heading structure, derived from the document body by the typed tree in
	// sphere/documents/ast.go.
	//
	// It is computed on save and stored, so a reader does not have to parse the HTML to
	// navigate a document. It is also what makes the AST load-bearing: a package nothing
	// calls is dropped by the linker and ships nowhere, and the AST has to be reachable
	// before anything can be built on it.
	Outline      []DocumentOutlineEntry `json:"outline,omitempty"`
	Author       string                 `json:"author,omitempty"`
	LastModified time.Time              `json:"last_modified"`
	Versions     []DocumentVersion      `json:"versions,omitempty"`
	PendingDiffs []TrackChangeProposal  `json:"pending_diffs,omitempty"`
	TemplateID   string                 `json:"template_id,omitempty"`
	LinkedTripID string                 `json:"linked_trip_id,omitempty"`
	LinkedPlanID string                 `json:"linked_plan_id,omitempty"`
}

// DocumentVersionSummary describes a version without its body.
//
// A document may carry dozens of versions, each a full copy of the body. Listing them with
// their content would put every version of every document into a single response, so the list
// carries only what a chooser needs and the body is fetched for the one version selected.
type DocumentVersionSummary struct {
	VersionID string    `json:"version_id"`
	Timestamp time.Time `json:"timestamp"`
	Summary   string    `json:"summary"`
	Author    string    `json:"author"`
	// Bytes is the size of the stored body, so a chooser can tell a small edit from a rewrite.
	Bytes int `json:"bytes"`
	// Current marks the version whose body matches the document as it stands now.
	Current bool `json:"current"`
}

// DocumentVersion is one stored snapshot of a document body.
type DocumentVersion struct {
	VersionID   string    `json:"version_id"`
	Timestamp   time.Time `json:"timestamp"`
	Summary     string    `json:"summary"`
	ContentHTML string    `json:"content_html"`
	Author      string    `json:"author"`
}

type TrackChangeProposal struct {
	DiffID       string    `json:"diff_id"`
	ProposedBy   string    `json:"proposed_by"` // e.g. "AETHEL // AI Core"
	Timestamp    time.Time `json:"timestamp"`
	Explanation  string    `json:"explanation"`
	OriginalText string    `json:"original_text"`
	ProposedText string    `json:"proposed_text"`
	Status       string    `json:"status"` // "pending", "accepted", "rejected"
	// Occurrence is which instance of OriginalText this proposal means, zero-based.
	//
	// Without it, applying a change used strings.Replace with a count of 1, so a snippet
	// appearing twice was always changed at its first occurrence and nothing recorded which
	// one the proposer meant. "August" in a heading and "August" in a paragraph are two
	// different edits.
	Occurrence int `json:"occurrence"`
	// AnchorBefore is the text immediately preceding the intended occurrence at the time the
	// proposal was made. It is what lets the change still be found after the document was
	// edited elsewhere: Occurrence alone shifts when text is inserted above it.
	AnchorBefore string `json:"anchor_before,omitempty"`
	// Applied records that accepting this proposal actually changed the body, as opposed to
	// being accepted while its text could no longer be located.
	Applied bool `json:"applied,omitempty"`
}

// DocumentOutlineEntry is one heading of a document, with its position in the tree.
//
// Level is the heading depth and Index is its order among all headings, so a reader can
// offer navigation without walking the body itself.
type DocumentOutlineEntry struct {
	Level int    `json:"level"`
	Title string `json:"title"`
	Index int    `json:"index"`
}

// PlanObject models structured plans with goals, milestones, dependencies, and agent runs.
type PlanObject struct {
	ID           string           `json:"id"`
	Title        string           `json:"title"`
	Objective    string           `json:"objective"`
	TargetDate   string           `json:"target_date,omitempty"`
	Status       string           `json:"status"` // "draft", "active", "in_progress", "completed", "paused"
	Milestones   []PlanMilestone  `json:"milestones,omitempty"`
	Tasks        []PlanTask       `json:"tasks,omitempty"`
	Dependencies []PlanDependency `json:"dependencies,omitempty"`
	LinkedRunIDs []string         `json:"linked_run_ids,omitempty"`
	ProgressPct  int              `json:"progress_pct"`
	CreatedAt    time.Time        `json:"created_at"`
	UpdatedAt    time.Time        `json:"updated_at"`
}

type PlanMilestone struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	DueDate     string `json:"due_date,omitempty"`
	Completed   bool   `json:"completed"`
	Order       int    `json:"order"`
}

type PlanTask struct {
	ID           string   `json:"id"`
	MilestoneID  string   `json:"milestone_id,omitempty"`
	Title        string   `json:"title"`
	Status       string   `json:"status"`             // "pending", "in_progress", "blocked", "completed"
	Assignee     string   `json:"assignee,omitempty"` // e.g. "AETHEL // Agent", "OPERATOR"
	LinkedRunID  string   `json:"linked_run_id,omitempty"`
	DependsOnIDs []string `json:"depends_on_ids,omitempty"`
}

type PlanDependency struct {
	FromTaskID string `json:"from_task_id"`
	ToTaskID   string `json:"to_task_id"`
	Type       string `json:"type"` // "blocks", "relates_to"
}

// ResearchItem models evidence clippings, citations, and notes collected into Research Projects.
type ResearchItem struct {
	ID            string    `json:"id"`
	ProjectID     string    `json:"project_id"`
	Title         string    `json:"title"`
	SourceURL     string    `json:"source_url,omitempty"`
	SourceTitle   string    `json:"source_title,omitempty"`
	ExtractedText string    `json:"extracted_text"`
	KeyTakeaway   string    `json:"key_takeaway,omitempty"`
	Provenance    string    `json:"provenance,omitempty"` // e.g. "SHADOW Collector", "Aethel Browser", "Global Watch"
	CapturedAt    time.Time `json:"captured_at"`
	Tags          []string  `json:"tags,omitempty"`
	// Confidence is an assessment, not a property of capture. Empty or
	// ConfidenceUnassessed means nobody assessed it; it must never be filled in
	// just because the record has a source.
	Confidence string `json:"confidence,omitempty"`
}

// ConfidenceUnassessed marks a record whose reliability nobody has assessed.
//
// It is deliberately not one of HIGH/MEDIUM/LOW. Capturing text and stamping it "HIGH"
// made every clip look evaluated; a consumer must be able to see that it was not.
const ConfidenceUnassessed = "UNASSESSED"

type ResearchProject struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	ItemCount   int       `json:"item_count"`
	Tags        []string  `json:"tags,omitempty"`
	Status      string    `json:"status"` // "active", "archived", "briefing_ready"
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// NoteObject is the Scratch Notes document stored as a Sphere object.
//
// It is deliberately text, not markup: the notes app never renders HTML, and
// storing text removes the sanitizer question entirely.
type NoteObject struct {
	ID        string    `json:"id"`
	Content   string    `json:"content"`
	CharCount int       `json:"char_count"`
	Author    string    `json:"author,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// RelationObject is an evidence-tied edge between two Sphere objects.//
// The scalar `LinkedIDs` fields on individual types could only say "something is
// linked"; they could not say what the link means, where it came from, or which
// evidence supports it. This is the edge model: a typed, provenance-bearing relation
// stored as its own object. Both endpoints must exist and must not be tombstoned when
// the relation is created, so a relation cannot dangle.
type RelationObject struct {
	ID     string `json:"id"`
	FromID string `json:"from_id"`
	ToID   string `json:"to_id"`
	// Type is the meaning of the edge, from a closed vocabulary (see
	// sphere/relations.RelationTypes). A free-form type would make the graph unqueryable.
	Type string `json:"type"`
	// Provenance names what asserts this relation: "operator", "agent", an app id, etc.
	Provenance string `json:"provenance,omitempty"`
	// EvidenceIDs point at objects that support the relation (clips, documents, runs).
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
	// Confidence is an assessment; empty means ConfidenceUnassessed.
	Confidence string    `json:"confidence,omitempty"`
	Note       string    `json:"note,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// AttachmentObject is the metadata record for one binary attachment.
//
// The bytes live in a content-addressed blob directory (file name = SHA-256), not in the
// JSON object; the record keeps owner, display name, size and hash. The hash is verified
// again on every read, so a truncated or tampered blob is refused instead of served.
type AttachmentObject struct {
	ID       string `json:"id"`
	ObjectID string `json:"object_id"`
	FileName string `json:"file_name"`
	// ContentType is what the uploader declared. It is metadata only: the download
	// endpoint always serves application/octet-stream with nosniff and an attachment
	// disposition, so a declared text/html or image/svg+xml cannot execute on the app origin.
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	SHA256      string    `json:"sha256"`
	CreatedAt   time.Time `json:"created_at"`
}

// BrowserTabState models persistent browser sessions and tabs in Sphere Browser 2.0.
type BrowserTabState struct {
	TabID         string    `json:"tab_id"`
	URL           string    `json:"url"`
	Title         string    `json:"title"`
	Favicon       string    `json:"favicon,omitempty"`
	IsActive      bool      `json:"is_active"`
	IsLoading     bool      `json:"is_loading"`
	AIControlling bool      `json:"ai_controlling"`
	LastUpdated   time.Time `json:"last_updated"`
}

// DesktopWindowState models persistent window geometry and states per virtual desktop.
type DesktopWindowState struct {
	AppID       string `json:"app_id"`
	Desktop     string `json:"desktop"`
	Left        int    `json:"left"`
	Top         int    `json:"top"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	ZIndex      int    `json:"z_index"`
	IsMinimized bool   `json:"is_minimized"`
	IsMaximized bool   `json:"is_maximized"`
	IsOpen      bool   `json:"is_open"`
}

type DesktopWorkspaceState struct {
	ActiveDesktop VirtualDesktop                `json:"active_desktop"`
	AmbientLevel  int                           `json:"ambient_level"`
	Windows       map[string]DesktopWindowState `json:"windows"`
	LastSaved     time.Time                     `json:"last_saved"`
}

// SendToPayload models the cross-app entity transfer contract.
type SendToPayload struct {
	SourceApp  string                 `json:"source_app"`
	TargetApp  string                 `json:"target_app"`
	ObjectType ObjectType             `json:"object_type"`
	ObjectID   string                 `json:"object_id,omitempty"`
	Title      string                 `json:"title"`
	Content    string                 `json:"content"`
	Metadata   map[string]interface{} `json:"metadata,omitempty"`
}

func (p *SendToPayload) Validate() error {
	if strings.TrimSpace(p.SourceApp) == "" {
		return errors.New("source_app is required")
	}
	if strings.TrimSpace(p.TargetApp) == "" {
		return errors.New("target_app is required")
	}
	if strings.TrimSpace(p.Title) == "" && strings.TrimSpace(p.Content) == "" {
		return errors.New("title or content is required")
	}
	return nil
}

// GenerateID produces a typed, collision-resistant identifier.
//
// The suffix used to be time.Now().UnixNano() % 1000000, which repeats every millisecond
// and is not a source of uniqueness at all: two objects created with the same prefix in
// the same millisecond received byte-identical IDs. Because Put is an upsert with no
// duplicate rejection, the second object silently overwrote the first. The suffix is now
// drawn from crypto/rand, which is what an identifier actually needs.
//
// The timestamp stays in the middle for a different reason: it is readable and it sorts
// approximately by creation, which makes a log or a file listing legible. It carries no
// uniqueness guarantee and is not relied on for one.
//
// Legacy IDs remain valid. An ID is an opaque string everywhere it is used, so existing
// objects keep working without migration.
func GenerateID(prefix string) string {
	ts := time.Now().UTC().Format("20060102-150405")
	// crypto/rand.Text returns a random string and takes no error to handle: the source
	// either produces entropy or the process stops. That is the right failure mode here,
	// because a predictable fallback would reintroduce the collision this function exists
	// to remove — and it avoids both a swallowed error and a panic of our own.
	suffix := rand.Text()
	return fmt.Sprintf("%s-%s-%s", strings.ToUpper(prefix), ts, suffix[:10])
}
