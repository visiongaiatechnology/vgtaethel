// STATUS: DIAMANT VGT SUPREME
package browser

// BROWSER SESSION INTEGRITY
//
// The session manager backs the Sphere browser surface and the agent's browser
// tools. It had no tests, and two defects were found by inspection:
//
//   - NewTab returned the stored pointer, so a caller could mutate session state
//     without the lock, racing every reader and the tab list the UI renders.
//   - Tab ids came from time.Now().UnixNano()%100000, which collides when two
//     tabs are opened within the same 100 microsecond window; the second tab then
//     silently overwrote the first.

import (
	"fmt"
	"sync"
	"testing"
)

func TestNewTabReturnsAnIndependentCopy(t *testing.T) {
	manager := NewSessionManager()
	tab := manager.NewTab("https://example.org", "Beispiel")
	tab.Title = "MUTATED"
	tab.AIControlling = true

	stored, ok := manager.GetActiveTab()
	if !ok {
		t.Fatal("no active tab")
	}
	if stored.Title != "Beispiel" {
		t.Errorf("mutating a returned tab changed the session: %q", stored.Title)
	}
	if stored.AIControlling {
		t.Error("mutating a returned tab changed the session's AI control state")
	}
}

// TestRapidTabCreationDoesNotCollide is the regression guard for the derived id.
// Opening tabs in a tight loop is exactly how the agent opens several sources.
func TestRapidTabCreationDoesNotCollide(t *testing.T) {
	manager := NewSessionManager()
	const tabs = 500
	seen := make(map[string]bool, tabs+1)
	for index := 0; index < tabs; index++ {
		tab := manager.NewTab(fmt.Sprintf("https://example.org/%d", index), fmt.Sprintf("Tab %d", index))
		if seen[tab.TabID] {
			t.Fatalf("tab id %q was handed out twice after %d tabs", tab.TabID, index)
		}
		seen[tab.TabID] = true
	}
	if open := len(manager.GetTabs()); open != tabs+1 {
		t.Fatalf("session holds %d tabs, want %d", open, tabs+1)
	}
}

func TestOnlyOneTabIsActive(t *testing.T) {
	manager := NewSessionManager()
	for index := 0; index < 5; index++ {
		manager.NewTab(fmt.Sprintf("https://example.org/%d", index), "")
	}
	active := 0
	for _, tab := range manager.GetTabs() {
		if tab.IsActive {
			active++
		}
	}
	if active != 1 {
		t.Fatalf("%d tabs are active, want exactly 1", active)
	}
	current, ok := manager.GetActiveTab()
	if !ok {
		t.Fatal("no active tab after opening several")
	}
	if current.TabID != "tab-6" {
		t.Fatalf("the newest tab is not active: %s", current.TabID)
	}
}

func TestSwitchTabRejectsUnknownTab(t *testing.T) {
	manager := NewSessionManager()
	if err := manager.SwitchTab("does-not-exist"); err == nil {
		t.Fatal("switching to an unknown tab succeeded")
	}
	created := manager.NewTab("https://example.org", "Beispiel")
	if err := manager.SwitchTab("tab-1"); err != nil {
		t.Fatalf("switching to a known tab failed: %v", err)
	}
	current, _ := manager.GetActiveTab()
	if current.TabID != "tab-1" {
		t.Fatalf("active tab is %s after switching to tab-1", current.TabID)
	}
	if after := manager.GetTabs(); len(after) != 2 {
		t.Fatalf("switching changed the tab count to %d", len(after))
	}
	_ = created
}

func TestCloseTabKeepsOneTabAndIsDeterministic(t *testing.T) {
	manager := NewSessionManager()
	if err := manager.CloseTab("tab-1"); err == nil {
		t.Fatal("closing the last remaining tab succeeded")
	}
	second := manager.NewTab("https://example.org", "Beispiel")
	third := manager.NewTab("https://example.net", "Zweite")
	if err := manager.CloseTab(third.TabID); err != nil {
		t.Fatalf("closing a tab failed: %v", err)
	}
	// The active tab was closed, so the lowest remaining id must become active —
	// deterministically, not by map iteration order.
	current, ok := manager.GetActiveTab()
	if !ok {
		t.Fatal("no active tab after closing the active one")
	}
	if current.TabID != "tab-1" {
		t.Fatalf("active tab is %s, want the lowest remaining id tab-1", current.TabID)
	}
	_ = second
}

func TestUpdateTabStateMutatesTheSession(t *testing.T) {
	manager := NewSessionManager()
	if err := manager.UpdateTabState("missing", "https://example.org", "x", true); err == nil {
		t.Fatal("updating an unknown tab succeeded")
	}
	if err := manager.UpdateTabState("tab-1", "https://example.org", "Beispiel", true); err != nil {
		t.Fatalf("updating a known tab failed: %v", err)
	}
	current, _ := manager.GetActiveTab()
	if current.URL != "https://example.org" || current.Title != "Beispiel" || !current.AIControlling {
		t.Fatalf("the update did not reach the session: %+v", current)
	}
	// An empty value must not clear an existing field.
	if err := manager.UpdateTabState("tab-1", "", "", false); err != nil {
		t.Fatal(err)
	}
	current, _ = manager.GetActiveTab()
	if current.URL != "https://example.org" || current.Title != "Beispiel" {
		t.Fatalf("an empty update cleared stored values: %+v", current)
	}
}

// TestConcurrentTabAccessIsRaceFree exercises the manager the way the UI and the
// agent do: several readers while tabs are opened, switched and closed.
func TestConcurrentTabAccessIsRaceFree(t *testing.T) {
	manager := NewSessionManager()
	var waitGroup sync.WaitGroup
	stop := make(chan struct{})

	for reader := 0; reader < 6; reader++ {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = manager.GetTabs()
				_, _ = manager.GetActiveTab()
			}
		}()
	}

	opened := make([]string, 0, 60)
	for index := 0; index < 60; index++ {
		tab := manager.NewTab(fmt.Sprintf("https://example.org/%d", index), "")
		opened = append(opened, tab.TabID)
		_ = manager.SwitchTab(tab.TabID)
	}
	for index := 0; index < len(opened)/2; index++ {
		_ = manager.CloseTab(opened[index])
	}
	close(stop)
	waitGroup.Wait()

	if tabs := manager.GetTabs(); len(tabs) == 0 {
		t.Fatal("all tabs were closed")
	}
}
