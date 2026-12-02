// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/dashboard/manifest_test.go
// Purpose: The widget manifest must be derived from the same definitions the snapshot uses, and
// must fail closed when a registered app no longer backs a card.

package dashboard

import (
	"errors"
	"strings"
	"testing"

	"go-aethel/sphere"
)

func manifestApps(t *testing.T) []sphere.AppManifest {
	t.Helper()
	return sphere.DefaultAppManifests()
}

func buildDefaultManifest(t *testing.T) Manifest {
	t.Helper()
	manifest, err := BuildManifest(manifestApps(t))
	if err != nil {
		t.Fatalf("BuildManifest over the default apps failed: %v", err)
	}
	return manifest
}

func TestBuildManifestFromDefaultApps(t *testing.T) {
	manifest := buildDefaultManifest(t)

	if manifest.SchemaVersion != ManifestSchemaVersion {
		t.Fatalf("schema version = %d", manifest.SchemaVersion)
	}
	if manifest.UpdatedAt.IsZero() {
		t.Fatal("manifest has no timestamp")
	}
	wantIDs := WidgetIDs()
	if manifest.Count != len(wantIDs) || len(manifest.Widgets) != len(wantIDs) {
		t.Fatalf("manifest serves %d widgets, want %d", len(manifest.Widgets), len(wantIDs))
	}
	for index, widget := range manifest.Widgets {
		if widget.ID != wantIDs[index] {
			t.Fatalf("widget %d is %q, want %q (stable order)", index, widget.ID, wantIDs[index])
		}
		if widget.Order != index {
			t.Fatalf("widget %q has order %d, want %d", widget.ID, widget.Order, index)
		}
		if strings.TrimSpace(widget.Title) == "" {
			t.Fatalf("widget %q has no title", widget.ID)
		}
		if strings.TrimSpace(widget.Capability) == "" || strings.TrimSpace(widget.DeepLinkApp) == "" {
			t.Fatalf("widget %q does not name a capability and deep-link app: %+v", widget.ID, widget)
		}
	}
	byID := make(map[string]WidgetManifest, len(manifest.Widgets))
	for _, widget := range manifest.Widgets {
		byID[widget.ID] = widget
	}
	for id, wantType := range map[string]string{
		"travel":   "trip",
		"planner":  "plan",
		"research": "project",
		"runs":     "run",
	} {
		if byID[id].ObjectType != wantType {
			t.Fatalf("widget %q object type = %q, want %q", id, byID[id].ObjectType, wantType)
		}
	}
	// These two cards show data without a single stored entity; claiming an object type would
	// make the frontend offer a deep link that resolves to nothing.
	for _, id := range []string{"markets", "weather"} {
		if byID[id].ObjectType != "" {
			t.Fatalf("widget %q claims object type %q but has no entity", id, byID[id].ObjectType)
		}
	}
}

func TestManifestMatchesSnapshotDefinitions(t *testing.T) {
	manifest := buildDefaultManifest(t)
	snapshot := NewService(Sources{}).Snapshot("")

	if len(snapshot.Widgets) != len(manifest.Widgets) {
		t.Fatalf("snapshot has %d widgets, manifest serves %d", len(snapshot.Widgets), len(manifest.Widgets))
	}
	for index, widget := range snapshot.Widgets {
		entry := manifest.Widgets[index]
		if widget.ID != entry.ID {
			t.Fatalf("widget %d: snapshot id %q vs manifest id %q", index, widget.ID, entry.ID)
		}
		if widget.Title != entry.Title {
			t.Fatalf("widget %q title drift: snapshot %q vs manifest %q", widget.ID, widget.Title, entry.Title)
		}
		if widget.AppID != entry.DeepLinkApp {
			t.Fatalf("widget %q deep-link drift: snapshot %q vs manifest %q", widget.ID, widget.AppID, entry.DeepLinkApp)
		}
	}
}

func TestBuildManifestFailsClosedWhenAnAppIsMissing(t *testing.T) {
	apps := manifestApps(t)
	withoutWeather := make([]sphere.AppManifest, 0, len(apps))
	for _, app := range apps {
		if app.AppID == "weather" {
			continue
		}
		withoutWeather = append(withoutWeather, app)
	}
	if _, err := BuildManifest(withoutWeather); !errors.Is(err, ErrManifestInvalid) {
		t.Fatalf("missing weather app error = %v, want ErrManifestInvalid", err)
	}
}

func TestBuildManifestFailsClosedWhenCapabilityOrObjectTypeDisappears(t *testing.T) {
	apps := manifestApps(t)
	for index := range apps {
		switch apps[index].AppID {
		case "market":
			apps[index].Capabilities = []string{"object.read"}
		case "travel":
			apps[index].ObjectTypes = []sphere.ObjectType{sphere.TypeBooking}
		}
	}
	if _, err := BuildManifest(apps); !errors.Is(err, ErrManifestInvalid) {
		t.Fatalf("stripped capability/object type error = %v, want ErrManifestInvalid", err)
	}
	if _, err := BuildManifest(nil); !errors.Is(err, ErrManifestInvalid) {
		t.Fatalf("empty app list error = %v, want ErrManifestInvalid", err)
	}
}

func TestValidateWidgetManifestRejectsMalformedEntries(t *testing.T) {
	appIndex := make(map[string]sphere.AppManifest)
	for _, app := range manifestApps(t) {
		appIndex[app.AppID] = app
	}
	valid := WidgetManifest{
		ID: "travel", Title: "AKTIVE REISE", ObjectType: "trip",
		Capability: "travel.read", DeepLinkApp: "travel", Order: 0,
	}
	cases := map[string]WidgetManifest{
		"empty id":        {ID: "", Title: "T", Capability: "travel.read", DeepLinkApp: "travel"},
		"unsafe id":       {ID: "Travel Card", Title: "T", Capability: "travel.read", DeepLinkApp: "travel"},
		"empty title":     {ID: "travel", Title: "   ", Capability: "travel.read", DeepLinkApp: "travel"},
		"control title":   {ID: "travel", Title: "A\x00B", Capability: "travel.read", DeepLinkApp: "travel"},
		"unknown app":     {ID: "travel", Title: "T", Capability: "travel.read", DeepLinkApp: "nowhere"},
		"unknown cap":     {ID: "travel", Title: "T", Capability: "travel.admin", DeepLinkApp: "travel"},
		"foreign type":    {ID: "travel", Title: "T", ObjectType: "document", Capability: "travel.read", DeepLinkApp: "travel"},
		"negative order":  {ID: "travel", Title: "T", Capability: "travel.read", DeepLinkApp: "travel", Order: -1},
		"oversized order": {ID: "travel", Title: "T", Capability: "travel.read", DeepLinkApp: "travel", Order: manifestMaxOrder + 1},
	}
	for name, entry := range cases {
		entry := entry
		t.Run(name, func(t *testing.T) {
			err := validateWidgetManifest(entry, appIndex, make(map[string]bool))
			if !errors.Is(err, ErrManifestInvalid) {
				t.Fatalf("error = %v, want ErrManifestInvalid", err)
			}
		})
	}
	if err := validateWidgetManifest(valid, appIndex, make(map[string]bool)); err != nil {
		t.Fatalf("valid entry was rejected: %v", err)
	}
	seen := map[string]bool{"travel": true}
	if err := validateWidgetManifest(valid, appIndex, seen); !errors.Is(err, ErrManifestInvalid) {
		t.Fatalf("duplicate id error = %v, want ErrManifestInvalid", err)
	}
}

func TestValidManifestToken(t *testing.T) {
	for _, valid := range []string{"travel", "market.read", "research_item", "sphere.plan.create"} {
		if !validManifestToken(valid) {
			t.Fatalf("token %q was rejected", valid)
		}
	}
	for _, invalid := range []string{"", "Travel", "a b", "a/b", "ü", strings.Repeat("a", manifestMaxIDRunes+1)} {
		if validManifestToken(invalid) {
			t.Fatalf("token %q was accepted", invalid)
		}
	}
}
