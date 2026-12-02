// STATUS: DIAMANT VGT SUPREME
package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go-aethel/intelligence"
	"go-aethel/osint"
)

func TestGlobalWatchMonitorWritesPrivateLocalReport(t *testing.T) {
	tmp := t.TempDir()
	store := intelligence.NewIntelligenceStore(filepath.Join(tmp, "intelligence.json"))
	if err := store.ProposeEvent(intelligence.IntelligenceEvent{Title: "Test alert", Source: "test", Confidence: 90, Severity: "high"}); err != nil {
		t.Fatalf("event: %v", err)
	}
	monitor := osint.NewGlobalWatchMonitor(store, filepath.Join(tmp, "schedule.json"), filepath.Join(tmp, "reports"))
	path, err := monitor.GenerateReport()
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat report: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("report permissions too broad: %o", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "Test alert") {
		t.Fatalf("report content invalid: %v %q", err, string(data))
	}
	if err := monitor.Configure(true, 5); err == nil {
		t.Fatal("unsafe interval accepted")
	}
	if err := monitor.Configure(true, 15); err != nil {
		t.Fatalf("configure: %v", err)
	}
	if !monitor.Snapshot().Enabled {
		t.Fatal("schedule not enabled")
	}
	if err := monitor.Configure(false, 15); err != nil {
		t.Fatalf("disable: %v", err)
	}
}

// TestOSINTPromptPersistAndCustomCollectorAndPseudonym drives shipped osint + intelligence paths.
func TestOSINTPromptPersistAndCustomCollectorAndPseudonym(t *testing.T) {
	tmp := t.TempDir()
	// Persist via real osint helper used by handlers
	promptPath := filepath.Join(tmp, "osint_briefing_prompt.txt")
	prompt := "Custom sovereign OSINT prompt for test."
	if err := osint.PersistOSINTBriefingPrompt(promptPath, prompt); err != nil {
		t.Fatalf("persist prompt: %v", err)
	}
	read, err := os.ReadFile(promptPath)
	if err != nil || string(read) != prompt {
		t.Fatalf("prompt not persisted correctly: %v %q", err, string(read))
	}

	// Custom collector via engine (real OSINTEngine + Add/Remove)
	eng := osint.NewOSINTEngine(filepath.Join(tmp, "osint_feeds.json"))
	cfg := osint.OSINTCollectorConfig{Name: "MyCustomRSS", Type: "rss", URL: "https://example.test/feed.xml", Domain: intelligence.DomainCyber, Enabled: true, Priority: 3}
	if err := eng.AddCollector(cfg); err != nil {
		t.Fatalf("add custom collector: %v", err)
	}
	cfgs := eng.GetConfigs()
	found := false
	for _, c := range cfgs {
		if c.Name == "MyCustomRSS" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("custom collector not in GetConfigs")
	}
	if err := eng.RemoveCollector("MyCustomRSS"); err != nil {
		t.Fatalf("remove custom: %v", err)
	}

	// Pseudonym + SealEvidence on real intelligence.IntelligenceStore
	store := intelligence.NewIntelligenceStore(filepath.Join(tmp, "intel.json"))
	c, _ := store.CreateCase("Test case for custom", "test")
	ev, err := store.SealEvidence(c.ID, "custom-source", "https://ex.test", "evidence body for hash and pseudonym test", "operator")
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	if ev.SHA256 == "" || !ev.Sealed {
		t.Fatal("evidence not sealed with hash")
	}
	ent, err := store.AddEntity(c.ID, "John Doe", "person", 80)
	if err != nil {
		t.Fatalf("add person entity: %v", err)
	}
	if !strings.HasPrefix(ent.Label, "GX-PER-") {
		t.Fatalf("person not pseudonymized, got %s", ent.Label)
	}
}
