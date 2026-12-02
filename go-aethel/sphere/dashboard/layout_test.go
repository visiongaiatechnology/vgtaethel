// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/dashboard/layout_test.go
// Purpose: Per-desktop layout validation, defaults and atomic persistence.

package dashboard

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/sphere"
)

func testLayoutPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "sphere", "dashboard_layouts.json")
}

func newTestLayoutStore(t *testing.T) *LayoutStore {
	t.Helper()
	store, err := NewLayoutStore(testLayoutPath(t))
	if err != nil {
		t.Fatalf("NewLayoutStore: %v", err)
	}
	return store
}

func TestDefaultLayoutCoversEveryManifestWidget(t *testing.T) {
	for _, desktop := range DesktopIDs() {
		layout, err := DefaultLayout(sphere.VirtualDesktop(desktop))
		if err != nil {
			t.Fatalf("DefaultLayout(%s): %v", desktop, err)
		}
		if layout.SchemaVersion != LayoutSchemaVersion {
			t.Fatalf("%s default schema version = %d", desktop, layout.SchemaVersion)
		}
		if !layout.UpdatedAt.IsZero() {
			t.Fatalf("%s default layout claims it was saved: %v", desktop, layout.UpdatedAt)
		}
		wantIDs := WidgetIDs()
		if len(layout.Cards) != len(wantIDs) {
			t.Fatalf("%s default has %d cards, want %d", desktop, len(layout.Cards), len(wantIDs))
		}
		for index, card := range layout.Cards {
			if card.ID != wantIDs[index] || card.Order != index || !card.Visible {
				t.Fatalf("%s default card %d = %+v, want %q visible at order %d", desktop, index, card, wantIDs[index], index)
			}
		}
	}
}

func TestDefaultLayoutRejectsUnknownDesktop(t *testing.T) {
	if _, err := DefaultLayout(sphere.VirtualDesktop("MOBILE")); !errors.Is(err, ErrInvalidLayout) {
		t.Fatalf("error = %v, want ErrInvalidLayout", err)
	}
	if _, err := DefaultLayout(""); !errors.Is(err, ErrInvalidLayout) {
		t.Fatalf("empty desktop error = %v, want ErrInvalidLayout", err)
	}
}

func TestLayoutSaveLoadRoundTrip(t *testing.T) {
	path := testLayoutPath(t)
	store, err := NewLayoutStore(path)
	if err != nil {
		t.Fatalf("NewLayoutStore: %v", err)
	}
	saved, err := store.Save(DesktopLayout{
		Desktop: sphere.DesktopWork,
		Cards: []LayoutCard{
			{ID: "weather", Order: 0, Visible: true},
			{ID: "travel", Order: 1, Visible: false},
			{ID: "runs", Order: 2, Visible: true},
		},
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.UpdatedAt.IsZero() {
		t.Fatal("saved layout was not stamped")
	}
	if saved.SchemaVersion != LayoutSchemaVersion {
		t.Fatalf("saved schema version = %d", saved.SchemaVersion)
	}

	reloaded, err := NewLayoutStore(path)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	got, err := reloaded.Get("WORK")
	if err != nil {
		t.Fatalf("Get after reload: %v", err)
	}
	if got.Desktop != sphere.DesktopWork || !got.UpdatedAt.Equal(saved.UpdatedAt) {
		t.Fatalf("reloaded layout metadata = %+v, want %+v", got, saved)
	}
	if len(got.Cards) != 3 || got.Cards[1].ID != "travel" || got.Cards[1].Visible {
		t.Fatalf("reloaded cards = %+v", got.Cards)
	}

	// A desktop without a saved layout still answers with the default, not with WORK's cards.
	defaultPersonal, err := reloaded.Get("PERSONAL")
	if err != nil {
		t.Fatalf("Get PERSONAL: %v", err)
	}
	if !defaultPersonal.UpdatedAt.IsZero() || len(defaultPersonal.Cards) != len(WidgetIDs()) {
		t.Fatalf("PERSONAL did not fall back to the default layout: %+v", defaultPersonal)
	}
}

func TestLayoutsAreIndependentPerDesktop(t *testing.T) {
	store := newTestLayoutStore(t)
	if _, err := store.Save(DesktopLayout{
		Desktop: sphere.DesktopPersonal,
		Cards:   []LayoutCard{{ID: "weather", Order: 3, Visible: false}},
	}); err != nil {
		t.Fatalf("save PERSONAL: %v", err)
	}
	if _, err := store.Save(DesktopLayout{
		Desktop: sphere.DesktopResearch,
		Cards:   []LayoutCard{{ID: "research", Order: 0, Visible: true}},
	}); err != nil {
		t.Fatalf("save RESEARCH: %v", err)
	}
	personal, err := store.Get("PERSONAL")
	if err != nil {
		t.Fatalf("Get PERSONAL: %v", err)
	}
	research, err := store.Get("RESEARCH")
	if err != nil {
		t.Fatalf("Get RESEARCH: %v", err)
	}
	if len(personal.Cards) != 1 || personal.Cards[0].ID != "weather" || personal.Cards[0].Visible {
		t.Fatalf("PERSONAL layout = %+v", personal.Cards)
	}
	if len(research.Cards) != 1 || research.Cards[0].ID != "research" {
		t.Fatalf("RESEARCH layout = %+v", research.Cards)
	}
}

func TestLayoutStoreRejectsInvalidLayouts(t *testing.T) {
	store := newTestLayoutStore(t)
	tooManyCards := make([]LayoutCard, MaxLayoutCards+1)
	unknownCard := []LayoutCard{{ID: "invented-card", Order: 0, Visible: true}}
	duplicateID := []LayoutCard{{ID: "travel", Order: 0, Visible: true}, {ID: "travel", Order: 1, Visible: true}}
	duplicateOrder := []LayoutCard{{ID: "travel", Order: 5, Visible: true}, {ID: "weather", Order: 5, Visible: true}}
	negativeOrder := []LayoutCard{{ID: "travel", Order: -1, Visible: true}}
	oversizedOrder := []LayoutCard{{ID: "travel", Order: MaxLayoutOrder + 1, Visible: true}}

	cases := map[string]DesktopLayout{
		"unknown desktop": {Desktop: "MOBILE"},
		"unknown card":    {Desktop: sphere.DesktopPersonal, Cards: unknownCard},
		"duplicate id":    {Desktop: sphere.DesktopPersonal, Cards: duplicateID},
		"duplicate order": {Desktop: sphere.DesktopPersonal, Cards: duplicateOrder},
		"negative order":  {Desktop: sphere.DesktopPersonal, Cards: negativeOrder},
		"oversized order": {Desktop: sphere.DesktopPersonal, Cards: oversizedOrder},
		"too many cards":  {Desktop: sphere.DesktopPersonal, Cards: tooManyCards},
		"foreign schema":  {Desktop: sphere.DesktopPersonal, SchemaVersion: LayoutSchemaVersion + 1},
	}
	for name, layout := range cases {
		layout := layout
		t.Run(name, func(t *testing.T) {
			if _, err := store.Save(layout); !errors.Is(err, ErrInvalidLayout) {
				t.Fatalf("error = %v, want ErrInvalidLayout", err)
			}
		})
	}
	// A rejected save must not have wiped anything: PERSONAL still answers with the default.
	layout, err := store.Get("PERSONAL")
	if err != nil {
		t.Fatalf("Get after rejected saves: %v", err)
	}
	if len(layout.Cards) != len(WidgetIDs()) {
		t.Fatalf("rejected saves changed the stored layout: %+v", layout.Cards)
	}
}

func TestLayoutGetRejectsUnknownDesktop(t *testing.T) {
	store := newTestLayoutStore(t)
	if _, err := store.Get("MOBILE"); !errors.Is(err, ErrInvalidLayout) {
		t.Fatalf("error = %v, want ErrInvalidLayout", err)
	}
}

func TestLayoutStoreRefusesCorruptOrOversizedFiles(t *testing.T) {
	corruptPath := testLayoutPath(t)
	if err := os.MkdirAll(filepath.Dir(corruptPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(corruptPath, []byte("{ this is not a layout"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewLayoutStore(corruptPath); err == nil {
		t.Fatal("corrupt layout store was accepted")
	}

	oversizedPath := testLayoutPath(t)
	if err := os.MkdirAll(filepath.Dir(oversizedPath), 0o700); err != nil {
		t.Fatal(err)
	}
	oversized := []byte(`{"schema_version":1,"layouts":{}}` + strings.Repeat(" ", maxLayoutFileBytes))
	if err := os.WriteFile(oversizedPath, oversized, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewLayoutStore(oversizedPath); err == nil {
		t.Fatal("oversized layout store was accepted")
	}
}

func TestLayoutStoreWritesTheDocumentAtomicallyAndWithoutResidue(t *testing.T) {
	path := testLayoutPath(t)
	store, err := NewLayoutStore(path)
	if err != nil {
		t.Fatalf("NewLayoutStore: %v", err)
	}
	if _, err := store.Save(DesktopLayout{
		Desktop: sphere.DesktopTravel,
		Cards:   []LayoutCard{{ID: "travel", Order: 0, Visible: true}},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read layout document: %v", err)
	}
	var document layoutFile
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("layout document is not JSON: %v", err)
	}
	if document.SchemaVersion != LayoutSchemaVersion || len(document.Layouts) != 1 {
		t.Fatalf("layout document = %+v", document)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("atomic write left a temp file behind: %s", entry.Name())
		}
	}
}
