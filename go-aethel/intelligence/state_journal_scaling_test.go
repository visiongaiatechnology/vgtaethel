package intelligence

// STATE JOURNAL SCALING
//
// Every save appends one sealed journal entry, and the journal is never rotated:
// the directory grows by one file per mutation for the lifetime of the
// installation. Verification reads and decrypts every entry, and it runs on every
// GET /v1/intelligence/analysis — so the endpoint gets slower the longer Aethel
// runs, with no bound.
//
// These tests make the growth measurable and pin the bound.

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func journalStore(t *testing.T) *Store {
	t.Helper()
	store := NewStore(filepath.Join(t.TempDir(), "intel.json"), NewEventBus())
	return store
}

func journalEntryCount(t *testing.T, store *Store) int {
	t.Helper()
	entries, err := readStateJournal(store.path + ".journal")
	if err != nil {
		t.Fatalf("cannot read the journal: %v", err)
	}
	return len(entries)
}

// TestStateJournalVerificationCostIsBounded is the property that matters: the
// analysis endpoint must not degrade as the installation accumulates history.
func TestStateJournalVerificationCostIsBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("timing comparison skipped in short mode")
	}
	store := journalStore(t)

	for index := 0; index < 40; index++ {
		if err := store.save(); err != nil {
			t.Fatalf("save %d failed: %v", index, err)
		}
	}
	smallEntries := journalEntryCount(t, store)
	smallStart := time.Now()
	if err := store.VerifyStateJournal(); err != nil {
		t.Fatalf("verification failed after %d entries: %v", smallEntries, err)
	}
	small := time.Since(smallStart)

	for index := 0; index < 360; index++ {
		if err := store.save(); err != nil {
			t.Fatalf("save %d failed: %v", index, err)
		}
	}
	largeEntries := journalEntryCount(t, store)
	largeStart := time.Now()
	if err := store.VerifyStateJournal(); err != nil {
		t.Fatalf("verification failed after %d entries: %v", largeEntries, err)
	}
	large := time.Since(largeStart)

	t.Logf("verification: %d entries = %s, %d entries = %s", smallEntries, small, largeEntries, large)

	// The journal must stay bounded, so ten times the history must not mean ten
	// times the work.
	if largeEntries > 400 {
		t.Fatalf("the journal kept %d entries; it is not rotated", largeEntries)
	}
	if small <= 0 {
		small = time.Microsecond
	}
	if ratio := float64(large) / float64(small); ratio > 20 {
		t.Fatalf("verification cost grew %.1fx with the journal; the endpoint degrades without bound", ratio)
	}
}

// TestStateJournalStaysBounded pins the invariant directly: however many times the
// store persists, the journal directory must not grow without limit.
func TestStateJournalStaysBounded(t *testing.T) {
	store := journalStore(t)
	const saves = 260
	for index := 0; index < saves; index++ {
		if err := store.save(); err != nil {
			t.Fatalf("save %d failed: %v", index, err)
		}
	}
	entries := journalEntryCount(t, store)
	t.Logf("%d saves produced %d journal entries", saves, entries)
	if entries > maximumStateJournalEntries {
		t.Fatalf("the journal holds %d entries, above the bound of %d", entries, maximumStateJournalEntries)
	}
	// The chain must still verify after rotation, and must still detect the state
	// it was written for.
	if err := store.VerifyStateJournal(); err != nil {
		t.Fatalf("verification failed after rotation: %v", err)
	}
}

// TestStateJournalRotationKeepsTheChainVerifiable guards the security property:
// rotation must produce a valid chain, not a broken one.
func TestStateJournalRotationKeepsTheChainVerifiable(t *testing.T) {
	store := journalStore(t)
	for index := 0; index < maximumStateJournalEntries+30; index++ {
		if err := store.save(); err != nil {
			t.Fatalf("save %d failed: %v", index, err)
		}
	}
	entries, err := readStateJournal(store.path + ".journal")
	if err != nil {
		t.Fatalf("the journal is unreadable after rotation: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("the journal is empty after rotation")
	}
	if !entries[0].Anchor {
		t.Fatal("the retained window does not start at an anchor, so the chain has no valid root")
	}
	previous := ""
	for index, entry := range entries {
		if index > 0 {
			if entry.Revision != entries[index-1].Revision+1 {
				t.Fatalf("revision sequence breaks at %d: %d follows %d", index, entry.Revision, entries[index-1].Revision)
			}
			if entry.PreviousHash != previous {
				t.Fatalf("hash chain breaks at revision %d", entry.Revision)
			}
			if entry.Anchor {
				t.Fatalf("an unexpected anchor appears at revision %d", entry.Revision)
			}
		}
		if entry.EventHash != hashStateJournalEntry(entry) {
			t.Fatalf("entry hash is invalid at revision %d", entry.Revision)
		}
		previous = entry.EventHash
	}
	if err := store.VerifyStateJournal(); err != nil {
		t.Fatalf("verification failed: %v", err)
	}
}

// TestJournalEntriesAreRemovedNotJustIgnored proves rotation reclaims the disk
// rather than merely hiding the files from the reader.
func TestJournalEntriesAreRemovedNotJustIgnored(t *testing.T) {
	store := journalStore(t)
	for index := 0; index < maximumStateJournalEntries+20; index++ {
		if err := store.save(); err != nil {
			t.Fatalf("save %d failed: %v", index, err)
		}
	}
	directory := store.path + ".journal"
	names, err := readStateJournalNames(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) > maximumStateJournalEntries {
		t.Fatalf("%d journal files remain on disk, above the bound of %d", len(names), maximumStateJournalEntries)
	}
	_ = fmt.Sprint(names)
}
