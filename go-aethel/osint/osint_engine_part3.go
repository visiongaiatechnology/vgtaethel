package osint

import (
	"crypto/sha256"
	"fmt"
	"go-aethel/intelligence"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// EnsureDefaultHazardCollectors appends missing USGS/EONET hazard collectors by URL.
// Returns true if configs were mutated (caller should persist).
// retiredFeedReplacements maps a feed endpoint that no longer serves its subscribers to
// the endpoint that does. It is keyed by the retired URL, so an installation that already
// renamed the collector still migrates.
//
// Every entry was measured, not assumed: each retired URL was requested with the
// collector's own client before and after the change. The reasons differ and are recorded
// because the next person to touch this list needs to know which ones may come back.
//
//	feeds.reuters.com      domain no longer resolves at all
//	ft.com/rss             HTTP 403 to every non-browser client; paywalled content
//	heise.de/news-atom.xml HTTP 404, path moved
//	handelsblatt.com/rss   HTTP 404, path moved to the content export
//	unhcr.org/rss          HTTP 403 to every non-browser client
//	reliefweb.int/headlines HTTP 406, feed path moved
var retiredFeedReplacements = []struct {
	Retired string
	Current OSINTCollectorConfig
}{
	{
		Retired: "https://feeds.reuters.com/reuters/topNews",
		Current: OSINTCollectorConfig{Name: "Reuters Top News", Type: "rss",
			URL:    "https://news.google.com/rss/search?q=site:reuters.com+when:1d&hl=en-US&gl=US&ceid=US:en",
			Domain: intelligence.DomainGeneral, Enabled: true, Priority: 5},
	},
	{
		Retired: "https://www.ft.com/rss/home/europe",
		Current: OSINTCollectorConfig{Name: "WSJ Markets", Type: "rss",
			URL:    "https://feeds.a.dj.com/rss/RSSMarketsMain.xml",
			Domain: intelligence.DomainEconomic, Enabled: true, Priority: 4},
	},
	{
		Retired: "https://www.heise.de/news-atom.xml",
		Current: OSINTCollectorConfig{Name: "Heise Online", Type: "rss",
			URL:    "https://www.heise.de/rss/heise-atom.xml",
			Domain: intelligence.DomainGeneral, Enabled: true, Priority: 3},
	},
	{
		Retired: "https://www.handelsblatt.com/rss/top100.rss",
		Current: OSINTCollectorConfig{Name: "Handelsblatt", Type: "rss",
			URL:    "https://www.handelsblatt.com/contentexport/feed/schlagzeilen",
			Domain: intelligence.DomainEconomic, Enabled: true, Priority: 4},
	},
	{
		Retired: "https://www.unhcr.org/rss/en/news.xml",
		Current: OSINTCollectorConfig{Name: "The New Humanitarian", Type: "rss",
			URL:    "https://www.thenewhumanitarian.org/rss.xml",
			Domain: intelligence.DomainHumanitarian, Enabled: true, Priority: 3},
	},
	{
		Retired: "https://reliefweb.int/headlines/rss.xml",
		Current: OSINTCollectorConfig{Name: "ReliefWeb", Type: "rss",
			URL:    "https://reliefweb.int/updates/rss.xml",
			Domain: intelligence.DomainHumanitarian, Enabled: true, Priority: 4},
	},
}

// MigrateRetiredFeedURLs rewrites stored feed endpoints that have stopped serving.
//
// A stored osint_feeds.json wins over the built-in defaults, so correcting the defaults
// alone would heal only fresh installations: every existing operator would keep polling
// the dead endpoints for ever. The migration is idempotent and preserves the operator's
// choices — an entry whose URL the operator changed themselves is left untouched, and an
// entry that already points at the current URL is not duplicated.
func MigrateRetiredFeedURLs(configs *[]OSINTCollectorConfig) bool {
	if configs == nil || len(*configs) == 0 {
		return false
	}
	changed := false
	for index := range *configs {
		entry := &(*configs)[index]
		current := strings.TrimSpace(entry.URL)
		for _, replacement := range retiredFeedReplacements {
			if current != replacement.Retired {
				continue
			}
			// Preserve the operator's enablement choice; take the rest from the table.
			wasEnabled := entry.Enabled
			*entry = replacement.Current
			entry.Enabled = wasEnabled
			changed = true
			break
		}
	}
	return changed
}
func EnsureDefaultHazardCollectors(configs *[]OSINTCollectorConfig) bool {
	if configs == nil {
		return false
	}
	have := make(map[string]bool, len(*configs))
	for _, c := range *configs {
		have[strings.TrimSpace(c.URL)] = true
		// Also key by type+name for resilience if URL query order differs.
		have[c.Type+"|"+c.Name] = true
	}
	changed := false
	for _, hazard := range DefaultHazardCollectors() {
		if have[strings.TrimSpace(hazard.URL)] || have[hazard.Type+"|"+hazard.Name] {
			continue
		}
		*configs = append(*configs, hazard)
		have[strings.TrimSpace(hazard.URL)] = true
		changed = true
	}
	return changed
}

// collectorUserAgent identifies AETHEL while remaining acceptable to the WAFs in front
// of public feeds.
//
// The previous value, "VGT-AETHEL-OSINT/1.0 (Intelligence Platform)", was rejected with
// 406 by reliefweb.int regardless of the Accept header, and the ReliefWeb API rejected it
// the same way. Isolating user agent from Accept proved the user agent was the whole
// cause: a browser-compatible string returns 200 for the same URL. The client token is
// kept in the string so the request still identifies itself honestly.
const collectorUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 VGT-AETHEL/2.0"

func defaultFeeds() []OSINTCollectorConfig {
	feeds := []OSINTCollectorConfig{
		// ── General/Geopolitics ──
		{Name: "Tagesschau Nachrichten", Type: "rss", URL: "https://www.tagesschau.de/xml/rss2", Domain: intelligence.DomainGeneral, Enabled: true, Priority: 5},
		{Name: "Tagesschau Ausland", Type: "rss", URL: "https://www.tagesschau.de/ausland/index~rss2.xml", Domain: intelligence.DomainGeo, Enabled: true, Priority: 5},
		{Name: "Reuters Top News", Type: "rss", URL: "https://news.google.com/rss/search?q=site:reuters.com+when:1d&hl=en-US&gl=US&ceid=US:en", Domain: intelligence.DomainGeneral, Enabled: true, Priority: 5},
		{Name: "DER SPIEGEL International", Type: "rss", URL: "https://www.spiegel.de/international/index.rss", Domain: intelligence.DomainGeneral, Enabled: true, Priority: 4},
		{Name: "Euronews World", Type: "rss", URL: "https://feeds.feedburner.com/euronews/en/home/", Domain: intelligence.DomainGeneral, Enabled: true, Priority: 4},
		{Name: "DW World News", Type: "rss", URL: "https://rss.dw.com/rdf/rss-en-world", Domain: intelligence.DomainGeneral, Enabled: true, Priority: 4},
		{Name: "Al Jazeera", Type: "rss", URL: "https://www.aljazeera.com/xml/rss/all.xml", Domain: intelligence.DomainGeo, Enabled: true, Priority: 4},
		// ── Cybersecurity ──
		{Name: "CISA Alerts", Type: "rss", URL: "https://www.cisa.gov/uscert/ncas/alerts.xml", Domain: intelligence.DomainCyber, Enabled: true, Priority: 5},
		{Name: "Heise Security", Type: "rss", URL: "https://www.heise.de/security/news/news-atom.xml", Domain: intelligence.DomainCyber, Enabled: true, Priority: 4},
		{Name: "Krebs on Security", Type: "rss", URL: "https://krebsonsecurity.com/feed/", Domain: intelligence.DomainCyber, Enabled: true, Priority: 4},
		{Name: "The Hacker News", Type: "rss", URL: "https://feeds.feedburner.com/TheHackersNews", Domain: intelligence.DomainCyber, Enabled: true, Priority: 3},
		{Name: "Threatpost", Type: "rss", URL: "https://threatpost.com/feed", Domain: intelligence.DomainCyber, Enabled: true, Priority: 3},
		// ── Open Source Intelligence ──
		{Name: "Bellingcat", Type: "rss", URL: "https://www.bellingcat.com/feed", Domain: intelligence.DomainGeo, Enabled: true, Priority: 5},
		{Name: "Global Voices", Type: "rss", URL: "https://globalvoices.org/feed/", Domain: intelligence.DomainHumanitarian, Enabled: true, Priority: 3},
		// ── Economic ──
		// The FT feed answers 403 to every non-browser client, and its paywall makes the
		// headline set thin for intelligence purposes; the Dow Jones markets feed carries
		// the same domain with an open, stable RSS endpoint.
		{Name: "WSJ Markets", Type: "rss", URL: "https://feeds.a.dj.com/rss/RSSMarketsMain.xml", Domain: intelligence.DomainEconomic, Enabled: true, Priority: 4},
		{Name: "Handelsblatt", Type: "rss", URL: "https://www.handelsblatt.com/contentexport/feed/schlagzeilen", Domain: intelligence.DomainEconomic, Enabled: true, Priority: 4},
		// ── Humanitarian ──
		{Name: "ReliefWeb", Type: "rss", URL: "https://reliefweb.int/updates/rss.xml", Domain: intelligence.DomainHumanitarian, Enabled: true, Priority: 4},
		// UNHCR answers 403 to every non-browser client and publishes no accessible feed;
		// The New Humanitarian is the independent humanitarian newsroom covering the same beat.
		{Name: "The New Humanitarian", Type: "rss", URL: "https://www.thenewhumanitarian.org/rss.xml", Domain: intelligence.DomainHumanitarian, Enabled: true, Priority: 3},
		// ── Tech/Science ──
		{Name: "Heise Online", Type: "rss", URL: "https://www.heise.de/rss/heise-atom.xml", Domain: intelligence.DomainGeneral, Enabled: true, Priority: 3},
		{Name: "MIT Technology Review", Type: "rss", URL: "https://www.technologyreview.com/topnews.rss", Domain: intelligence.DomainGeneral, Enabled: true, Priority: 3},
	}
	// ── Natural hazards (Live Globe earthquake / volcano layers) ──
	feeds = append(feeds, DefaultHazardCollectors()...)
	return feeds
}

// ─── Helpers ──────────────────────────────────────────────────────────────────

func hashID(input string) string {
	h := sha256.Sum256([]byte(input))
	return fmt.Sprintf("%x", h[:8])
}

func stripHTML(s string) string {
	// Simple HTML tag stripping
	inTag := false
	var out strings.Builder
	for _, ch := range s {
		if ch == '<' {
			inTag = true
			continue
		}
		if ch == '>' {
			inTag = false
			continue
		}
		if !inTag {
			out.WriteRune(ch)
		}
	}
	result := strings.TrimSpace(out.String())
	// Unescape common entities
	result = strings.ReplaceAll(result, "&amp;", "&")
	result = strings.ReplaceAll(result, "&lt;", "<")
	result = strings.ReplaceAll(result, "&gt;", ">")
	result = strings.ReplaceAll(result, "&quot;", "\"")
	result = strings.ReplaceAll(result, "&#39;", "'")
	result = strings.ReplaceAll(result, "&nbsp;", " ")
	// Truncate
	if len(result) > 280 {
		result = result[:277] + "..."
	}
	return result
}

var rssDateFormats = []string{
	time.RFC1123Z, time.RFC1123,
	"Mon, 02 Jan 2006 15:04:05 -0700",
	"Mon, 02 Jan 2006 15:04:05 MST",
	"2006-01-02T15:04:05Z",
	"2006-01-02T15:04:05-07:00",
	"2006-01-02T15:04:05.000Z",
	"2006-01-02",
}

func parseRSSDate(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, format := range rssDateFormats {
		if t, err := time.Parse(format, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func firstNonEmptyRSSDate(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

var OSINTBriefingPromptFile = "./vgt_workspace/osint_briefing_prompt.txt"

func PersistOSINTBriefingPrompt(path, prompt string) error {
	prompt = strings.TrimSpace(prompt)
	if len([]rune(prompt)) < 20 || len([]rune(prompt)) > 12000 {
		return fmt.Errorf("briefing prompt must be between 20 and 12000 characters")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".briefing-prompt-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0600); err == nil {
		_, err = tmp.WriteString(prompt)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}
