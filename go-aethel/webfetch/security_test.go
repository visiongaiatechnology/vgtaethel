// STATUS: DIAMANT VGT SUPREME
package webfetch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"go-aethel/security"
)

// specialUseIPv4Hosts are one address from every special-use range the canonical
// boundary must refuse. The web-fetch path is tested against the same table as the OSINT
// collectors and the browser resolver, because the defect FIND-008 fixed was two paths
// disagreeing about which ranges exist.
var specialUseIPv4Hosts = []string{
	"0.1.2.3",         // 0.0.0.0/8 "this network"
	"100.64.0.1",      // 100.64/10 carrier-grade NAT (lower boundary)
	"100.127.255.254", // 100.64/10 carrier-grade NAT (upper boundary)
	"192.0.0.1",       // 192.0.0/24 IETF protocol assignments
	"192.0.2.1",       // 192.0.2/24 TEST-NET-1
	"198.18.0.1",      // 198.18/15 benchmarking (lower boundary)
	"198.19.255.254",  // 198.18/15 benchmarking (upper boundary)
	"198.51.100.1",    // 198.51.100/24 TEST-NET-2
	"203.0.113.1",     // 203.0.113/24 TEST-NET-3
	"224.0.0.1",       // 224/4 multicast
	"240.0.0.1",       // 240/4 reserved (lower boundary)
	"255.255.255.255", // 240/4 reserved (broadcast)
}

// specialUseIPv6Hosts mirror the IPv6 side of the canonical boundary.
var specialUseIPv6Hosts = []string{
	"::1",              // loopback
	"::",               // unspecified
	"fe80::1",          // link-local unicast
	"fc00::1",          // unique-local/private
	"ff02::1",          // multicast
	"2001:db8::1",      // documentation range
	"::ffff:127.0.0.1", // IPv4-mapped loopback must be judged as its IPv4 form
}

func specialUseURLs() []string {
	urls := make([]string, 0, len(specialUseIPv4Hosts)+len(specialUseIPv6Hosts))
	for _, host := range specialUseIPv4Hosts {
		urls = append(urls, "https://"+host+"/admin")
	}
	for _, host := range specialUseIPv6Hosts {
		urls = append(urls, "https://["+host+"]/admin")
	}
	return urls
}

// TestNonPublicURLsAreRefusedBeforeAnyRequest is the SSRF contract: these must be
// rejected by validation, which happens before a socket is opened.
func TestNonPublicURLsAreRefusedBeforeAnyRequest(t *testing.T) {
	refused := map[string]string{
		"loopback by name":       "https://localhost/admin",
		"loopback dot localhost": "https://api.localhost/admin",
		"mDNS local":             "https://printer.local/status",
		"loopback literal":       "https://127.0.0.1/admin",
		"private 10/8":           "https://10.0.0.1/admin",
		"private 192.168/16":     "https://192.168.1.1/admin",
		"private 172.16/12":      "https://172.16.0.1/admin",
		"link local metadata":    "https://169.254.169.254/latest/meta-data/",
		"unspecified":            "https://0.0.0.0/",
		"plain http":             "http://example.com/",
		"file scheme":            "file:///etc/passwd",
		"gopher scheme":          "gopher://example.com/",
		"credentials in url":     "https://user:pass@example.com/",
		"non standard port":      "https://example.com:8443/",
		"empty":                  "",
	}
	for name, target := range refused {
		if err := security.ValidatePublicHTTPSURL(target); err == nil {
			t.Errorf("%s (%s) was accepted; it must be refused", name, target)
		}
	}
}

// TestFetchRefusesEverySpecialUseRangeBeforeAnyRequest covers the webfetch path itself:
// Fetch must fail with the typed policy sentinel for every special-use range, which it
// can only do before the request is constructed. A table that a weaker validator would
// pass (0.0.0.0/8, 100.64/10, TEST-NETs, 198.18/15, 240/4) is exactly the regression.
func TestFetchRefusesEverySpecialUseRangeBeforeAnyRequest(t *testing.T) {
	fetcher := NewFetcher(DefaultPolicy())
	for _, target := range specialUseURLs() {
		if _, err := fetcher.Fetch(context.Background(), target); !errors.Is(err, ErrNotPublicURL) {
			t.Errorf("%s was not refused with ErrNotPublicURL (err=%v)", target, err)
		}
	}
}

// TestPublicURLsAreAccepted guards the other direction. A validator that refuses
// everything passes the test above and breaks the feature.
func TestPublicURLsAreAccepted(t *testing.T) {
	accepted := []string{
		"https://example.com/",
		"https://example.com",
		"https://docs.example.com/guide/start?q=1#top",
		"https://example.com:443/path",
		"https://93.184.216.34/",
	}
	for _, target := range allowedTargets(accepted) {
		if err := security.ValidatePublicHTTPSURL(target); err != nil {
			t.Errorf("%s was refused: %v", target, err)
		}
	}
}

func allowedTargets(values []string) []string { return values }

// TestLargeCrawlCannotBeRequestedByArgument covers the rule that a tool argument may
// only reduce a ceiling. A caller that asks for more gets the default, not more.
func TestLargeCrawlCannotBeRequestedByArgument(t *testing.T) {
	policy := CrawlPolicy{MaxPages: 100000, MaxDepth: 99}
	normalized := policy.normalized()
	if normalized.MaxPages > 64 {
		t.Errorf("page ceiling normalised to %d, it must be clamped", normalized.MaxPages)
	}
	if normalized.MaxDepth > 4 {
		t.Errorf("depth ceiling normalised to %d, it must be clamped", normalized.MaxDepth)
	}
	// Same-site must stay on by default even when the caller set nothing.
	if !normalized.SameSiteOnly {
		t.Error("same-site restriction is off by default, which lets a crawl leave the site unasked")
	}
}

// TestCrawlStaysOnSiteUnlessExplicitlyAllowed covers the flag that has to be a
// deliberate act rather than a zero value.
func TestCrawlStaysOnSiteUnlessExplicitlyAllowed(t *testing.T) {
	base, _ := parsePublicURL("https://example.com/docs")
	same, _ := parsePublicURL("https://www.example.com/other")
	other, _ := parsePublicURL("https://evil.example.net/")
	sub, _ := parsePublicURL("https://api.example.com/v1")

	if !sameSite(base, same) {
		t.Error("www is treated as a different site from the bare host")
	}
	if sameSite(base, sub) {
		t.Error("a subdomain was treated as the same site; the comparison is deliberately host-exact so a crawl cannot wander across a whole domain")
	}
	if sameSite(base, other) {
		t.Error("a different registrable domain was treated as the same site")
	}
}

// TestCanonicalURLCollapsesEquivalentForms keeps the visited set from double-counting
// the same page, which would spend the page budget twice.
func TestCanonicalURLCollapsesEquivalentForms(t *testing.T) {
	a, _ := parsePublicURL("https://example.com/a")
	b, _ := parsePublicURL("https://example.com/a#section")
	c, _ := parsePublicURL("https://EXAMPLE.com/a")
	d, _ := parsePublicURL("https://example.com/")
	e, _ := parsePublicURL("https://example.com")

	if canonicalURL(a) != canonicalURL(b) {
		t.Error("a fragment produced a different canonical URL")
	}
	if canonicalURL(a) != canonicalURL(c) {
		t.Error("host case produced a different canonical URL")
	}
	if canonicalURL(d) != canonicalURL(e) {
		t.Error("an empty path and a root slash produced different canonical URLs")
	}
}

// TestPolicyDefaultsAreBounded guards against a zero value meaning "unlimited".
func TestPolicyDefaultsAreBounded(t *testing.T) {
	normalized := Policy{}.normalized()
	if normalized.MaxBytes <= 0 {
		t.Error("an unset byte ceiling normalised to zero, which means unbounded")
	}
	if normalized.Timeout <= 0 {
		t.Error("an unset timeout normalised to zero, which means no timeout")
	}
	if normalized.MaxRedirects <= 0 {
		t.Error("an unset redirect budget normalised to zero")
	}
	if normalized.MaxBytes > 32<<20 {
		t.Errorf("default byte ceiling is %d, larger than a fetch capability should accept", normalized.MaxBytes)
	}
}

// TestExtractionNeverTrustsTheContentTypeHeader covers the mislabelling case: a body
// that parses as JSON must be parsed as JSON whatever the header claims.
func TestExtractionNeverTrustsTheContentTypeHeader(t *testing.T) {
	body := []byte(`{"status":"ok","items":[{"id":1}]}`)
	document, err := Extract(body, "text/html", Bounds{})
	if err != nil {
		t.Fatalf("extraction failed: %v", err)
	}
	if document.Kind != KindJSON {
		t.Errorf("a JSON body announced as HTML was treated as %q", document.Kind)
	}
	if document.Structured == nil {
		t.Error("the JSON body was not decoded")
	}
}

// TestVisibleTextExcludesScriptAndStyle is the extraction rule an operator notices
// immediately when it breaks: JavaScript in an answer.
func TestVisibleTextExcludesScriptAndStyle(t *testing.T) {
	body := []byte(`<html><head><title>T</title><style>.x{color:red}</style></head>
	<body><script>var secretToken = "SHOULD_NOT_APPEAR";</script>
	<p>Sichtbarer Absatz.</p><noscript>NOSCRIPT_MARKER</noscript></body></html>`)
	document, err := Extract(body, "text/html", Bounds{})
	if err != nil {
		t.Fatalf("extraction failed: %v", err)
	}
	for _, forbidden := range []string{"SHOULD_NOT_APPEAR", "NOSCRIPT_MARKER", "secretToken", "color:red"} {
		if strings.Contains(document.Text, forbidden) {
			t.Errorf("the visible text contains %q, which a reader never sees", forbidden)
		}
	}
	if !strings.Contains(document.Text, "Sichtbarer Absatz") {
		t.Error("the visible paragraph is missing from the extracted text")
	}
	if document.Title != "T" {
		t.Errorf("title is %q, want T", document.Title)
	}
}

// TestTextTruncationDoesNotSplitRunes keeps multi-byte characters intact at the cut.
func TestTextTruncationDoesNotSplitRunes(t *testing.T) {
	body := []byte("<p>" + strings.Repeat("ä", 500) + "</p>")
	document, err := Extract(body, "text/html", Bounds{MaxTextRunes: 100})
	if err != nil {
		t.Fatalf("extraction failed: %v", err)
	}
	if !document.Truncated {
		t.Error("the text was cut without reporting Truncated")
	}
	if runes := []rune(document.Text); len(runes) > 100 {
		t.Errorf("text is %d runes, the ceiling was 100", len(runes))
	}
	if strings.ContainsRune(document.Text, '\uFFFD') {
		t.Error("the cut produced a replacement character, so a rune was split")
	}
}

// TestDeeplyNestedJSONIsBounded covers the stack-exhaustion vector. The decoder itself
// has no depth limit, which is why the guard exists.
func TestDeeplyNestedJSONIsBounded(t *testing.T) {
	body := []byte(strings.Repeat("[", 200) + strings.Repeat("]", 200))
	if _, err := Extract(body, "application/json", Bounds{MaxJSONDepth: 16}); err == nil {
		t.Error("a deeply nested JSON document was accepted despite the depth ceiling")
	}
}

// TestMalformedInputYieldsAPartialDocumentNotACrash covers the hostile-document rule.
func TestMalformedInputYieldsAPartialDocumentNotACrash(t *testing.T) {
	cases := map[string][]byte{
		"truncated html":   []byte("<html><body><p>unclosed"),
		"invalid utf8":     {0xff, 0xfe, '<', 'p', '>', 'x'},
		"unclosed comment": []byte("<html><!-- never closed"),
		"only markup":      []byte("<<<>>>"),
		"nul bytes":        {'<', 'p', '>', 0x00, 'x', '<', '/', 'p', '>'},
		"huge attribute":   []byte(`<p title="` + strings.Repeat("a", 100000) + `">x</p>`),
	}
	for name, body := range cases {
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Errorf("%s panicked: %v", name, recovered)
				}
			}()
			if _, err := Extract(body, "", Bounds{}); err != nil {
				// An error is acceptable; a panic is not.
				t.Logf("%s returned an error (acceptable): %v", name, err)
			}
		}()
	}
}

// TestXMLDocumentsDoNotExpandEntities covers the billion-laughs vector.
func TestXMLDocumentsDoNotExpandEntities(t *testing.T) {
	body := []byte(`<?xml version="1.0"?>
<!DOCTYPE rss [
  <!ENTITY a "AAAAAAAAAA">
  <!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;&a;&a;">
  <!ENTITY c "&b;&b;&b;&b;&b;&b;&b;&b;&b;&b;">
]>
<rss><channel><title>&c;</title><item><title>&c;</title></item></channel></rss>`)
	document, err := Extract(body, "application/rss+xml", Bounds{MaxTextRunes: 1000})
	if err != nil {
		t.Fatalf("extraction failed: %v", err)
	}
	// The entity must not have been expanded into a long run of A characters.
	if strings.Count(document.Text, "AAAA") > 4 {
		t.Errorf("the entity declaration was expanded: %d characters of expansion", len(document.Text))
	}
}

// TestFeedExtractionHandlesRSSAndAtom covers both feed shapes with one decoder.
func TestFeedExtractionHandlesRSSAndAtom(t *testing.T) {
	rss := []byte(`<rss version="2.0"><channel><title>Kanal</title>
	<item><title>Erster</title><link>https://example.com/1</link><pubDate>Mon, 06 Oct 2026 08:00:00 GMT</pubDate></item>
	</channel></rss>`)
	document, err := Extract(rss, "application/rss+xml", Bounds{})
	if err != nil || len(document.FeedItems) != 1 {
		t.Fatalf("RSS extraction produced %d items (err=%v)", len(document.FeedItems), err)
	}
	if document.FeedItems[0].Title != "Erster" || document.FeedItems[0].Link != "https://example.com/1" {
		t.Errorf("RSS item fields are wrong: %+v", document.FeedItems[0])
	}

	atom := []byte(`<feed xmlns="http://www.w3.org/2005/Atom"><title>Feed</title>
	<entry><title>Zweiter</title><link href="https://example.com/2" rel="alternate"/><updated>2026-10-06T08:00:00Z</updated></entry>
	</feed>`)
	document, err = Extract(atom, "application/atom+xml", Bounds{})
	if err != nil || len(document.FeedItems) != 1 {
		t.Fatalf("Atom extraction produced %d items (err=%v)", len(document.FeedItems), err)
	}
	if document.FeedItems[0].Title != "Zweiter" || document.FeedItems[0].Link != "https://example.com/2" {
		t.Errorf("Atom item fields are wrong: %+v", document.FeedItems[0])
	}
}

// TestLinkCollectionDropsNonNavigationalSchemes keeps the link list usable as a list
// of places to go next.
func TestLinkCollectionDropsNonNavigationalSchemes(t *testing.T) {
	body := []byte(`<html><body>
	<a href="https://example.com/real">Echt</a>
	<a href="javascript:alert(1)">JS</a>
	<a href="mailto:x@example.com">Mail</a>
	<a href="tel:+49000">Tel</a>
	<a href="#anchor">Anker</a>
	<a href="https://example.com/real">Doppelt</a>
	</body></html>`)
	document, err := Extract(body, "text/html", Bounds{})
	if err != nil {
		t.Fatalf("extraction failed: %v", err)
	}
	if len(document.Links) != 1 {
		urls := make([]string, 0, len(document.Links))
		for _, link := range document.Links {
			urls = append(urls, link.URL)
		}
		t.Errorf("expected exactly the one navigable link, got %d: %v", len(document.Links), urls)
	}
}

// TestTableColspanKeepsColumnsAligned is the subtle one: dropping a span shifts every
// following cell one column left, which still looks like a table and is wrong.
func TestTableColspanKeepsColumnsAligned(t *testing.T) {
	body := []byte(`<html><body><table>
	<tr><th>A</th><th>B</th><th>C</th></tr>
	<tr><td colspan="2">AB</td><td>C1</td></tr>
	<tr><td>A2</td><td>B2</td><td>C2</td></tr>
	</table></body></html>`)
	document, err := Extract(body, "text/html", Bounds{})
	if err != nil || len(document.Tables) != 1 {
		t.Fatalf("expected one table, got %d (err=%v)", len(document.Tables), err)
	}
	table := document.Tables[0]
	if len(table.Headers) != 3 {
		t.Fatalf("headers are %v, want three columns", table.Headers)
	}
	if len(table.Rows) != 2 {
		t.Fatalf("expected two data rows, got %d", len(table.Rows))
	}
	// The spanned row must still occupy three columns, with the value repeated.
	if len(table.Rows[0]) != 3 {
		t.Errorf("the spanned row has %d cells, want 3: %v", len(table.Rows[0]), table.Rows[0])
	}
	if len(table.Rows[1]) != 3 {
		t.Errorf("the following row has %d cells, want 3: %v", len(table.Rows[1]), table.Rows[1])
	}
}

// TestClientRenderedDetection covers the browser-fallback signal.
func TestClientRenderedDetection(t *testing.T) {
	shell := []byte(`<html><body><div id="root"></div>
	<script src="/a.js"></script><script src="/b.js"></script><script>boot();</script></body></html>`)
	document, _ := Extract(shell, "text/html", Bounds{})
	if !looksClientRendered(shell, document) {
		t.Error("an app shell with no text and three scripts was not recognised as client-rendered")
	}

	article := []byte(`<html><body><p>` + strings.Repeat("Echter Text. ", 60) + `</p>
	<script src="/a.js"></script><script src="/b.js"></script><script src="/c.js"></script></body></html>`)
	document, _ = Extract(article, "text/html", Bounds{})
	if looksClientRendered(article, document) {
		t.Error("a real article with scripts was misreported as client-rendered")
	}
}

// TestProvenanceDeduplicatesAndCites covers the record an answer is traced back to.
func TestProvenanceDeduplicatesAndCites(t *testing.T) {
	record := NewProvenance()
	result := Result{
		RequestedURL: "https://example.com/start",
		URL:          "https://example.com/final",
		StatusCode:   200,
		Bytes:        4096,
		FetchedAt:    time.Date(2026, 10, 6, 8, 0, 0, 0, time.UTC),
		ContentHash:  "abc",
		Document:     Document{Kind: KindHTML, Title: "Titel", Text: "Inhalt"},
	}
	record.Record(result, 0)
	// The same final URL reached by a different requested URL is the same source.
	record.Record(Result{RequestedURL: "https://example.com/other", URL: "https://example.com/final"}, 1)
	if record.Len() != 1 {
		t.Errorf("the same final URL was recorded %d times, it is one source", record.Len())
	}

	citation := record.Citation()
	for _, expected := range []string{"Titel", "https://example.com/final", "2026-10-06"} {
		if !strings.Contains(citation, expected) {
			t.Errorf("the citation is missing %q:\n%s", expected, citation)
		}
	}
}

// TestFailureReasonDoesNotDiscloseInternals covers the opaque-error rule. Transport
// errors name hosts and resolved addresses.
func TestFailureReasonDoesNotDiscloseInternals(t *testing.T) {
	for _, err := range []error{ErrNotPublicURL, ErrResponseTooLarge, context.DeadlineExceeded, context.Canceled} {
		reason := failureReason(err)
		if reason == "" {
			t.Errorf("%v produced an empty reason", err)
		}
		for _, forbidden := range []string{"127.0.0.1", "localhost", "dial", "tcp", "resolver"} {
			if strings.Contains(strings.ToLower(reason), forbidden) {
				t.Errorf("the reason %q discloses %q", reason, forbidden)
			}
		}
	}
}
