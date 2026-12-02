// STATUS: DIAMANT VGT SUPREME
package osint

// RETIRED FEED ENDPOINTS MUST HEAL EXISTING INSTALLATIONS
//
// Correcting defaultFeeds() fixes fresh installations only. A stored osint_feeds.json wins
// over the defaults, and every operator who has ever run Aethel has one — so without a
// migration the dead endpoints are polled for ever while the code claims to have fixed
// them. That is worse than not fixing them, because the fix is invisible.
//
// The migration is therefore tested as a contract: it rewrites what is retired, leaves
// what the operator chose, preserves enablement, is idempotent, and never duplicates.

import (
	"strings"
	"testing"
)

// legacyFeedConfig is what an installation created before the migration holds: the six
// endpoints that stopped serving, plus two that were always fine.
func legacyFeedConfig() []OSINTCollectorConfig {
	return []OSINTCollectorConfig{
		{Name: "Tagesschau Nachrichten", Type: "rss", URL: "https://www.tagesschau.de/xml/rss2", Enabled: true, Priority: 5},
		{Name: "Reuters Top News", Type: "rss", URL: "https://feeds.reuters.com/reuters/topNews", Enabled: true, Priority: 5},
		{Name: "Financial Times", Type: "rss", URL: "https://www.ft.com/rss/home/europe", Enabled: true, Priority: 4},
		{Name: "Heise Online", Type: "rss", URL: "https://www.heise.de/news-atom.xml", Enabled: true, Priority: 3},
		{Name: "Handelsblatt", Type: "rss", URL: "https://www.handelsblatt.com/rss/top100.rss", Enabled: true, Priority: 4},
		{Name: "UNHCR News", Type: "rss", URL: "https://www.unhcr.org/rss/en/news.xml", Enabled: true, Priority: 3},
		{Name: "ReliefWeb", Type: "rss", URL: "https://reliefweb.int/headlines/rss.xml", Enabled: true, Priority: 4},
		{Name: "Krebs on Security", Type: "rss", URL: "https://krebsonsecurity.com/feed/", Enabled: true, Priority: 4},
	}
}

// TestRetiredFeedEndpointsAreMigrated is the primary contract.
func TestRetiredFeedEndpointsAreMigrated(t *testing.T) {
	configs := legacyFeedConfig()
	if !MigrateRetiredFeedURLs(&configs) {
		t.Fatal("a configuration full of retired endpoints reported no change")
	}
	for _, retired := range retiredFeedReplacements {
		for _, config := range configs {
			if strings.TrimSpace(config.URL) == retired.Retired {
				t.Errorf("the retired endpoint %s survived the migration", retired.Retired)
			}
		}
		found := false
		for _, config := range configs {
			if strings.TrimSpace(config.URL) == retired.Current.URL {
				found = true
				if config.Name != retired.Current.Name {
					t.Errorf("%s carries the current URL but the name %q, want %q",
						retired.Current.URL, config.Name, retired.Current.Name)
				}
				if config.Type != "rss" {
					t.Errorf("%s has type %q, want rss", config.Name, config.Type)
				}
				if !config.Enabled {
					t.Errorf("%s was left disabled, so the corrected source is never polled", config.Name)
				}
			}
		}
		if !found {
			t.Errorf("the current endpoint %s is missing after the migration", retired.Current.URL)
		}
	}
	// Untouched sources survive unchanged.
	untouched := map[string]bool{
		"https://www.tagesschau.de/xml/rss2": false,
		"https://krebsonsecurity.com/feed/":  false,
	}
	for _, config := range configs {
		if _, expected := untouched[config.URL]; expected {
			untouched[config.URL] = true
		}
	}
	for url, seen := range untouched {
		if !seen {
			t.Errorf("the migration dropped an unrelated source: %s", url)
		}
	}
}

// TestFeedMigrationIsIdempotent keeps a restart from rewriting the file every time.
func TestFeedMigrationIsIdempotent(t *testing.T) {
	configs := legacyFeedConfig()
	if !MigrateRetiredFeedURLs(&configs) {
		t.Fatal("the first migration reported no change")
	}
	first := append([]OSINTCollectorConfig(nil), configs...)
	if MigrateRetiredFeedURLs(&configs) {
		t.Fatal("a second migration reported a change, so a restart rewrites the file every time")
	}
	if len(first) != len(configs) {
		t.Fatalf("the second migration changed the entry count: %d then %d", len(first), len(configs))
	}
	for index := range first {
		if first[index] != configs[index] {
			t.Errorf("entry %d changed on the second pass: %+v then %+v", index, first[index], configs[index])
		}
	}
}

// TestFeedMigrationPreservesOperatorEnablement is the least-surprise contract: an operator
// who disabled a source keeps it disabled, whatever the table says.
func TestFeedMigrationPreservesOperatorEnablement(t *testing.T) {
	configs := []OSINTCollectorConfig{
		{Name: "Financial Times", Type: "rss", URL: "https://www.ft.com/rss/home/europe", Enabled: false, Priority: 4},
	}
	if !MigrateRetiredFeedURLs(&configs) {
		t.Fatal("no migration happened")
	}
	if configs[0].Enabled {
		t.Error("the migration re-enabled a source the operator had switched off")
	}
	if configs[0].URL == "https://www.ft.com/rss/home/europe" {
		t.Error("the retired URL was not replaced")
	}
}

// TestFeedMigrationLeavesOperatorChosenSourcesAlone guards against a migration that
// rewrites anything it does not recognise.
func TestFeedMigrationLeavesOperatorChosenSourcesAlone(t *testing.T) {
	custom := []OSINTCollectorConfig{
		{Name: "Eigene Quelle", Type: "rss", URL: "https://example.org/feed.xml", Enabled: true, Priority: 2},
	}
	before := append([]OSINTCollectorConfig(nil), custom...)
	if MigrateRetiredFeedURLs(&custom) {
		t.Fatal("the migration modified a configuration with no retired endpoints")
	}
	if custom[0] != before[0] {
		t.Errorf("a custom source was rewritten: %+v then %+v", before[0], custom[0])
	}
	// And an entry the operator already repointed is left as they set it.
	repointed := []OSINTCollectorConfig{
		{Name: "Heise Online", Type: "rss", URL: "https://www.heise.de/rss/heise-atom.xml", Enabled: true, Priority: 3},
	}
	if MigrateRetiredFeedURLs(&repointed) {
		t.Error("an already-corrected entry was migrated again")
	}
}

// TestFeedMigrationHandlesHostileState keeps the migration from panicking on the shapes a
// hand-edited config file can take.
func TestFeedMigrationHandlesHostileState(t *testing.T) {
	cases := map[string][]OSINTCollectorConfig{
		"nil slice":   nil,
		"empty slice": {},
		"blank urls":  {{Name: "x", URL: "   "}, {Name: "y", URL: ""}},
		"duplicate retired": {
			{Name: "a", URL: "https://feeds.reuters.com/reuters/topNews"},
			{Name: "b", URL: "https://feeds.reuters.com/reuters/topNews"},
		},
	}
	for name, configs := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Fatalf("the migration panicked on %s: %v", name, recovered)
				}
			}()
			working := append([]OSINTCollectorConfig(nil), configs...)
			MigrateRetiredFeedURLs(&working)
			for _, config := range working {
				if strings.TrimSpace(config.URL) == "" {
					continue
				}
				if err := ValidatePublicCollectorURL(config.URL); err != nil {
					t.Errorf("%s left an endpoint the collector will refuse: %s (%v)",
						name, config.URL, err)
				}
			}
		})
	}
}

// TestEveryDefaultFeedPassesTheCollectorURLGate is the invariant over the built-in list.
// A default that fails its own validator is a source that can never be polled, and the
// failure would only ever appear as a warning in an operator's log.
func TestEveryDefaultFeedPassesTheCollectorURLGate(t *testing.T) {
	feeds := defaultFeeds()
	if len(feeds) == 0 {
		t.Fatal("the default feed list is empty")
	}
	seen := map[string]string{}
	for _, feed := range feeds {
		if strings.TrimSpace(feed.Name) == "" {
			t.Errorf("a default feed has no name: %+v", feed)
		}
		if err := ValidatePublicCollectorURL(feed.URL); err != nil {
			t.Errorf("default feed %q has an endpoint the collector refuses: %s (%v)",
				feed.Name, feed.URL, err)
		}
		if previous, duplicate := seen[feed.Name]; duplicate {
			t.Errorf("two default feeds share the name %q: %s and %s", feed.Name, previous, feed.URL)
		}
		seen[feed.Name] = feed.URL
	}
}

// TestNoDefaultFeedPointsAtARetiredEndpoint keeps the two lists from drifting: a default
// that still names a retired URL would be migrated away on every start.
func TestNoDefaultFeedPointsAtARetiredEndpoint(t *testing.T) {
	retired := map[string]bool{}
	for _, replacement := range retiredFeedReplacements {
		retired[replacement.Retired] = true
	}
	if len(retired) == 0 {
		t.Fatal("the replacement table is empty, so this check proves nothing")
	}
	for _, feed := range defaultFeeds() {
		if retired[strings.TrimSpace(feed.URL)] {
			t.Errorf("default feed %q still points at the retired endpoint %s",
				feed.Name, feed.URL)
		}
	}
}

// TestFeedReplacementTableIsWellFormed makes the table itself auditable: every entry needs
// a retired URL, a current URL that differs, and a current URL the collector accepts.
func TestFeedReplacementTableIsWellFormed(t *testing.T) {
	if len(retiredFeedReplacements) == 0 {
		t.Fatal("the replacement table is empty")
	}
	for _, replacement := range retiredFeedReplacements {
		if strings.TrimSpace(replacement.Retired) == "" {
			t.Error("a replacement entry has no retired URL")
		}
		if replacement.Retired == replacement.Current.URL {
			t.Errorf("the entry for %s replaces the URL with itself", replacement.Retired)
		}
		if err := ValidatePublicCollectorURL(replacement.Current.URL); err != nil {
			t.Errorf("the replacement for %s is not a collector-legal URL: %v",
				replacement.Retired, err)
		}
		if strings.TrimSpace(replacement.Current.Name) == "" {
			t.Errorf("the replacement for %s has no name", replacement.Retired)
		}
	}
}
