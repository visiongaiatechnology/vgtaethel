// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/dashboard/layout.go
// Purpose: Per-virtual-desktop card layouts — order and visibility — validated and persisted.
//
// A layout is an operator preference with a hard boundary: it may order and hide the cards the
// widget manifest defines, but it may not invent one, and it may not grow without a bound. The
// store writes one small JSON document atomically (temp file + rename), so a crash during save
// leaves the previous layout intact instead of a half-written file that fails to parse.

package dashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"go-aethel/sphere"
)

const (
	// LayoutSchemaVersion is the shape version of a stored per-desktop layout.
	LayoutSchemaVersion = 1
	// MaxLayoutCards bounds a saved layout. It matches the manifest bound: a layout cannot
	// describe more cards than the manifest can serve.
	MaxLayoutCards = MaxWidgetManifestEntries
	// MaxLayoutOrder bounds what an order value may be, independent of card count, so a
	// client cannot persist an arbitrary integer.
	MaxLayoutOrder = 1024
	// maxLayoutFileBytes bounds the document the store is willing to read. The real document
	// for six desktops is a few kilobytes; anything near this bound is not a layout.
	maxLayoutFileBytes = 256 << 10
	// maxStoredLayouts bounds the desktops a single file may describe.
	maxStoredLayouts = 32
)

// ErrInvalidLayout marks a layout the service refused. Handlers answer 400 and log the reason.
var ErrInvalidLayout = errors.New("dashboard layout is invalid")

// LayoutCard is one card's placement inside a desktop layout.
type LayoutCard struct {
	ID      string `json:"id"`
	Order   int    `json:"order"`
	Visible bool   `json:"visible"`
}

// DesktopLayout is one virtual desktop's card arrangement.
type DesktopLayout struct {
	Desktop       sphere.VirtualDesktop `json:"desktop"`
	SchemaVersion int                   `json:"schema_version"`
	Cards         []LayoutCard          `json:"cards"`
	// UpdatedAt is stamped by the store when the layout is persisted. A default layout that
	// was never saved therefore carries a zero timestamp and the UI knows it is not stored.
	UpdatedAt time.Time `json:"updated_at"`
}

// DesktopIDs returns the virtual desktops a layout may exist for.
func DesktopIDs() []string {
	return []string{
		string(sphere.DesktopPersonal),
		string(sphere.DesktopWork),
		string(sphere.DesktopResearch),
		string(sphere.DesktopTravel),
		string(sphere.DesktopProject),
		string(sphere.DesktopIncident),
	}
}

func validDesktop(desktop sphere.VirtualDesktop) bool {
	switch desktop {
	case sphere.DesktopPersonal, sphere.DesktopWork, sphere.DesktopResearch,
		sphere.DesktopTravel, sphere.DesktopProject, sphere.DesktopIncident:
		return true
	default:
		return false
	}
}

// DefaultLayout is the arrangement before the operator saved one: manifest order, all visible.
func DefaultLayout(desktop sphere.VirtualDesktop) (DesktopLayout, error) {
	desktop = sphere.VirtualDesktop(strings.TrimSpace(string(desktop)))
	if !validDesktop(desktop) {
		return DesktopLayout{}, fmt.Errorf("%w: unknown desktop %q", ErrInvalidLayout, boundedError(string(desktop)))
	}
	cards := make([]LayoutCard, 0, len(definitions))
	for order, def := range definitions {
		cards = append(cards, LayoutCard{ID: def.id, Order: order, Visible: true})
	}
	return DesktopLayout{
		Desktop:       desktop,
		SchemaVersion: LayoutSchemaVersion,
		Cards:         cards,
	}, nil
}

type layoutFile struct {
	SchemaVersion int                      `json:"schema_version"`
	Layouts       map[string]DesktopLayout `json:"layouts"`
}

// LayoutStore owns the layouts and the file they live in. One store per process is intended:
// Get and Save are safe for concurrent use, so two request handlers cannot interleave a read
// with another handler's write and drop a save.
//
// mu protects the in-memory map only and is never held across a disk write. writeMu serialises
// writers (it exists to be held across the atomic file replace); readers are not blocked by the
// disk, they keep answering from the last committed map until the new one is installed.
type LayoutStore struct {
	mu      sync.Mutex
	writeMu sync.Mutex
	path    string
	layouts map[string]DesktopLayout
	now     func() time.Time
}

// NewLayoutStore opens (or creates) the layout document at path. A missing file is an empty
// store; a corrupt or oversized file is an error, not silently replaced — overwriting it would
// destroy the operator's saved layouts with no way back.
func NewLayoutStore(path string) (*LayoutStore, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("dashboard layout store path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create dashboard layout directory: %w", err)
	}
	store := &LayoutStore{
		path:    path,
		layouts: make(map[string]DesktopLayout),
		now:     time.Now,
	}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

func (store *LayoutStore) load() error {
	data, exists, err := readBoundedFile(store.path, maxLayoutFileBytes)
	if err != nil {
		return fmt.Errorf("read dashboard layout store: %w", err)
	}
	if !exists {
		return nil
	}
	var document layoutFile
	if err := json.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("dashboard layout store %s is corrupt: %w", store.path, err)
	}
	if document.SchemaVersion != LayoutSchemaVersion {
		return fmt.Errorf("dashboard layout store has schema version %d, want %d", document.SchemaVersion, LayoutSchemaVersion)
	}
	if len(document.Layouts) > maxStoredLayouts {
		return fmt.Errorf("dashboard layout store describes %d desktops, above the %d bound", len(document.Layouts), maxStoredLayouts)
	}
	loaded := make(map[string]DesktopLayout, len(document.Layouts))
	for key, layout := range document.Layouts {
		normalized, err := normalizeLayout(layout)
		if err != nil {
			return fmt.Errorf("dashboard layout store entry %q: %w", boundedError(key), err)
		}
		if string(normalized.Desktop) != key {
			return fmt.Errorf("dashboard layout store entry %q names desktop %q", boundedError(key), string(normalized.Desktop))
		}
		loaded[key] = normalized
	}
	store.layouts = loaded
	return nil
}

// Get returns the saved layout for a desktop, or the default arrangement when none was saved.
func (store *LayoutStore) Get(desktop string) (DesktopLayout, error) {
	key := sphere.VirtualDesktop(strings.TrimSpace(desktop))
	if !validDesktop(key) {
		return DesktopLayout{}, fmt.Errorf("%w: unknown desktop %q", ErrInvalidLayout, boundedError(desktop))
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if layout, exists := store.layouts[string(key)]; exists {
		return copyLayout(layout), nil
	}
	return DefaultLayout(key)
}

// Save validates, stamps and persists a layout, then returns what was stored. The in-memory
// map is only replaced after the disk write succeeded, so a failed save never leaves the
// process answering with a layout the file does not contain. Writers are serialised by
// writeMu; the state lock is released before the write so a read never waits for the disk.
func (store *LayoutStore) Save(layout DesktopLayout) (DesktopLayout, error) {
	normalized, err := normalizeLayout(layout)
	if err != nil {
		return DesktopLayout{}, err
	}
	normalized.UpdatedAt = store.now().UTC()

	store.writeMu.Lock()
	defer store.writeMu.Unlock()

	store.mu.Lock()
	next := make(map[string]DesktopLayout, len(store.layouts)+1)
	for key, stored := range store.layouts {
		next[key] = stored
	}
	store.mu.Unlock()
	next[string(normalized.Desktop)] = normalized

	if err := store.persist(next); err != nil {
		return DesktopLayout{}, err
	}
	store.mu.Lock()
	store.layouts = next
	store.mu.Unlock()
	return copyLayout(normalized), nil
}

func (store *LayoutStore) persist(layouts map[string]DesktopLayout) error {
	payload, err := json.MarshalIndent(layoutFile{SchemaVersion: LayoutSchemaVersion, Layouts: layouts}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode dashboard layouts: %w", err)
	}
	directory := filepath.Dir(store.path)
	temp, err := os.CreateTemp(directory, ".dashboard-layouts-*.tmp")
	if err != nil {
		return fmt.Errorf("create dashboard layout temp file: %w", err)
	}
	tempPath := temp.Name()
	removeTemp := func() { _ = os.Remove(tempPath) }
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		removeTemp()
		return fmt.Errorf("restrict dashboard layout temp file: %w", err)
	}
	if _, err := temp.Write(payload); err != nil {
		_ = temp.Close()
		removeTemp()
		return fmt.Errorf("write dashboard layout temp file: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		removeTemp()
		return fmt.Errorf("flush dashboard layout temp file: %w", err)
	}
	if err := temp.Close(); err != nil {
		removeTemp()
		return fmt.Errorf("close dashboard layout temp file: %w", err)
	}
	if err := os.Rename(tempPath, store.path); err != nil {
		removeTemp()
		return fmt.Errorf("replace dashboard layout store: %w", err)
	}
	return nil
}

// normalizeLayout validates and canonicalises a layout: known desktop, known cards, unique IDs
// and orders, bounded size, sorted deterministically. The caller's value is not mutated.
func normalizeLayout(layout DesktopLayout) (DesktopLayout, error) {
	desktop := sphere.VirtualDesktop(strings.TrimSpace(string(layout.Desktop)))
	if !validDesktop(desktop) {
		return DesktopLayout{}, fmt.Errorf("%w: unknown desktop %q", ErrInvalidLayout, boundedError(string(layout.Desktop)))
	}
	schemaVersion := layout.SchemaVersion
	if schemaVersion == 0 {
		schemaVersion = LayoutSchemaVersion
	}
	if schemaVersion != LayoutSchemaVersion {
		return DesktopLayout{}, fmt.Errorf("%w: unsupported schema version %d", ErrInvalidLayout, schemaVersion)
	}
	if len(layout.Cards) > MaxLayoutCards {
		return DesktopLayout{}, fmt.Errorf("%w: %d cards exceed the %d-card bound", ErrInvalidLayout, len(layout.Cards), MaxLayoutCards)
	}
	known := knownWidgetIDs()
	seenIDs := make(map[string]bool, len(layout.Cards))
	seenOrders := make(map[int]bool, len(layout.Cards))
	cards := make([]LayoutCard, 0, len(layout.Cards))
	for _, card := range layout.Cards {
		cardID := strings.TrimSpace(card.ID)
		if !known[cardID] {
			return DesktopLayout{}, fmt.Errorf("%w: unknown card id %q", ErrInvalidLayout, boundedError(cardID))
		}
		if seenIDs[cardID] {
			return DesktopLayout{}, fmt.Errorf("%w: card id %q appears twice", ErrInvalidLayout, cardID)
		}
		if card.Order < 0 || card.Order > MaxLayoutOrder {
			return DesktopLayout{}, fmt.Errorf("%w: card %q has order %d outside 0..%d", ErrInvalidLayout, cardID, card.Order, MaxLayoutOrder)
		}
		if seenOrders[card.Order] {
			return DesktopLayout{}, fmt.Errorf("%w: order %d is used by more than one card", ErrInvalidLayout, card.Order)
		}
		seenIDs[cardID] = true
		seenOrders[card.Order] = true
		cards = append(cards, LayoutCard{ID: cardID, Order: card.Order, Visible: card.Visible})
	}
	sort.Slice(cards, func(left, right int) bool {
		if cards[left].Order != cards[right].Order {
			return cards[left].Order < cards[right].Order
		}
		return cards[left].ID < cards[right].ID
	})
	return DesktopLayout{
		Desktop:       desktop,
		SchemaVersion: LayoutSchemaVersion,
		Cards:         cards,
		UpdatedAt:     layout.UpdatedAt,
	}, nil
}

func copyLayout(layout DesktopLayout) DesktopLayout {
	copied := layout
	copied.Cards = append([]LayoutCard(nil), layout.Cards...)
	return copied
}

// readBoundedFile reads at most limit bytes. It reports a distinct error when the file is
// larger, instead of reading it fully and then rejecting it.
func readBoundedFile(path string, limit int64) ([]byte, bool, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > limit {
		return nil, false, fmt.Errorf("file exceeds the %d-byte bound", limit)
	}
	return data, true, nil
}
