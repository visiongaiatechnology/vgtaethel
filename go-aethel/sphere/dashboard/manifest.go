// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/dashboard/manifest.go
// Purpose: The served widget manifest — what a dashboard card is, what entity it opens and
// which capability it needs, derived from the registered Sphere app manifests.
//
// The dashboard used to hold its card list in JavaScript. A list in the browser cannot be
// validated: a card could name an app that does not exist, a capability no app advertises or
// an object type nothing persists, and the UI still rendered it. The manifest is built and
// validated here, against the kernel's app manifests, so the frontend renders a contract the
// backend has proven instead of a guess.

package dashboard

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go-aethel/sphere"
)

const (
	// ManifestSchemaVersion is the shape version of the served manifest.
	ManifestSchemaVersion = 1
	// MaxWidgetManifestEntries bounds the served list. It is the same bound the layout
	// validator applies, so a manifest can never describe more cards than a layout may hold.
	MaxWidgetManifestEntries = 32

	manifestMaxIDRunes    = 64
	manifestMaxTitleRunes = 120
	manifestMaxOrder      = 1024
)

// ErrManifestInvalid marks a manifest that failed validation. The handler answers with a
// generic, opaque error and logs the reason; the reason is for operators, not for clients.
var ErrManifestInvalid = errors.New("dashboard widget manifest is invalid")

// WidgetManifest is one dashboard card contract. It carries no values: the card's data comes
// from the snapshot endpoint, the manifest only says what the card is and where it links.
type WidgetManifest struct {
	ID string `json:"id"`
	// Title is the display title; the frontend must not invent a different one.
	Title string `json:"title"`
	// ObjectType is the stored entity type the card opens. Empty means the card has no single
	// stored entity (markets, weather) and must not offer an entity deep link.
	ObjectType string `json:"object_type,omitempty"`
	// Capability is the capability an app has to advertise for the card to be legitimate.
	Capability string `json:"capability"`
	// DeepLinkApp is the Sphere app that opens the card's entity.
	DeepLinkApp string `json:"deep_link_app"`
	// Order is the manifest's stable base order. The per-desktop layout may reorder it; it
	// never replaces the manifest, because a layout that dropped a card would hide it forever.
	Order int `json:"order"`
}

// Manifest is the whole served contract.
type Manifest struct {
	SchemaVersion int              `json:"schema_version"`
	Widgets       []WidgetManifest `json:"widgets"`
	Count         int              `json:"count"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

// WidgetIDs returns the dashboard widget IDs in their canonical order.
func WidgetIDs() []string {
	ids := make([]string, 0, len(definitions))
	for _, def := range definitions {
		ids = append(ids, def.id)
	}
	return ids
}

// BuildManifest validates the card definitions against the registered Sphere apps and returns
// the served manifest. It fails closed: an app that disappeared, a capability that is no
// longer advertised or an object type no app persists is an error, not a silently hidden card.
func BuildManifest(apps []sphere.AppManifest) (Manifest, error) {
	if len(definitions) == 0 {
		return Manifest{}, fmt.Errorf("%w: no widget definitions exist", ErrManifestInvalid)
	}
	if len(definitions) > MaxWidgetManifestEntries {
		return Manifest{}, fmt.Errorf("%w: %d widgets exceed the %d-entry bound", ErrManifestInvalid, len(definitions), MaxWidgetManifestEntries)
	}
	appIndex := make(map[string]sphere.AppManifest, len(apps))
	for _, app := range apps {
		if strings.TrimSpace(app.AppID) == "" {
			continue
		}
		appIndex[app.AppID] = app
	}
	seen := make(map[string]bool, len(definitions))
	widgets := make([]WidgetManifest, 0, len(definitions))
	for order, def := range definitions {
		entry := WidgetManifest{
			ID:          def.id,
			Title:       def.title,
			ObjectType:  string(def.objectType),
			Capability:  def.capability,
			DeepLinkApp: def.appID,
			Order:       order,
		}
		if err := validateWidgetManifest(entry, appIndex, seen); err != nil {
			return Manifest{}, err
		}
		widgets = append(widgets, entry)
	}
	return Manifest{
		SchemaVersion: ManifestSchemaVersion,
		Widgets:       widgets,
		Count:         len(widgets),
		UpdatedAt:     time.Now().UTC(),
	}, nil
}

func validateWidgetManifest(entry WidgetManifest, apps map[string]sphere.AppManifest, seen map[string]bool) error {
	if !validManifestToken(entry.ID) {
		return fmt.Errorf("%w: widget id %q is not a valid bounded token", ErrManifestInvalid, entry.ID)
	}
	if seen[entry.ID] {
		return fmt.Errorf("%w: widget id %q is defined twice", ErrManifestInvalid, entry.ID)
	}
	seen[entry.ID] = true
	if reason := invalidTitleReason(entry.Title); reason != "" {
		return fmt.Errorf("%w: widget %q has an invalid title: %s", ErrManifestInvalid, entry.ID, reason)
	}
	if !validManifestToken(entry.Capability) {
		return fmt.Errorf("%w: widget %q names an invalid capability %q", ErrManifestInvalid, entry.ID, entry.Capability)
	}
	if !validManifestToken(entry.DeepLinkApp) {
		return fmt.Errorf("%w: widget %q names an invalid deep-link app %q", ErrManifestInvalid, entry.ID, entry.DeepLinkApp)
	}
	if entry.Order < 0 || entry.Order > manifestMaxOrder {
		return fmt.Errorf("%w: widget %q has order %d outside 0..%d", ErrManifestInvalid, entry.ID, entry.Order, manifestMaxOrder)
	}
	app, exists := apps[entry.DeepLinkApp]
	if !exists {
		return fmt.Errorf("%w: widget %q deep-links to unregistered app %q", ErrManifestInvalid, entry.ID, entry.DeepLinkApp)
	}
	if entry.ObjectType != "" {
		if !appDeclaresObjectType(app, sphere.ObjectType(entry.ObjectType)) {
			return fmt.Errorf("%w: widget %q names object type %q which app %q does not persist", ErrManifestInvalid, entry.ID, entry.ObjectType, entry.DeepLinkApp)
		}
	}
	if !appDeclaresCapability(app, entry.Capability) {
		return fmt.Errorf("%w: widget %q requires capability %q which app %q does not advertise", ErrManifestInvalid, entry.ID, entry.Capability, entry.DeepLinkApp)
	}
	return nil
}

func appDeclaresCapability(app sphere.AppManifest, capability string) bool {
	for _, advertised := range app.Capabilities {
		if advertised == capability {
			return true
		}
	}
	return false
}

func appDeclaresObjectType(app sphere.AppManifest, objectType sphere.ObjectType) bool {
	for _, advertised := range app.ObjectTypes {
		if advertised == objectType {
			return true
		}
	}
	return false
}

// validManifestToken accepts the identifiers used for widget IDs, app IDs and capabilities:
// lower-case ASCII, digits, dot, underscore and hyphen, bounded in length. Anything else is a
// typo or an injection attempt and is refused before it can reach the frontend.
func validManifestToken(value string) bool {
	if value == "" || utf8.RuneCountInString(value) > manifestMaxIDRunes {
		return false
	}
	for _, runeValue := range value {
		switch {
		case runeValue >= 'a' && runeValue <= 'z':
		case runeValue >= '0' && runeValue <= '9':
		case runeValue == '.' || runeValue == '_' || runeValue == '-':
		default:
			return false
		}
	}
	return true
}

// invalidTitleReason reports why a title cannot be served, or "" when it can. Titles are
// static today, but the manifest is a served contract and must not rely on that.
func invalidTitleReason(title string) string {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return "it is empty"
	}
	if utf8.RuneCountInString(trimmed) > manifestMaxTitleRunes {
		return fmt.Sprintf("it exceeds %d characters", manifestMaxTitleRunes)
	}
	for _, runeValue := range trimmed {
		if unicode.IsControl(runeValue) {
			return "it contains control characters"
		}
	}
	return ""
}

// knownWidgetIDs is the membership set the layout validator uses. A layout may order and hide
// cards from this set; it may not invent a card.
func knownWidgetIDs() map[string]bool {
	known := make(map[string]bool, len(definitions))
	for _, def := range definitions {
		known[def.id] = true
	}
	return known
}
