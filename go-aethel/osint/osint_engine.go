package osint

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go-aethel/intelligence"
	"go-aethel/security"
)

// ─── Data Models ─────────────────────────────────────────────────────────────

// intelligence.OSINTDomain classifies the nature of an intelligence event

// intelligence.OSINTEvent is the universal on-globe data record

// gazetteerEntry for deterministic longest-match geo resolution (no map iteration randomness).
type gazetteerEntry struct {
	name string
	lat  float64
	lon  float64
}

// gazetteerEntries sorted longest-name-first, deduped. Pure deterministic.
var gazetteerEntries = []gazetteerEntry{
	// longest first
	{"united states", 37.0902, -95.7129},
	{"new york", 40.7128, -74.0060},
	{"hong kong", 22.3193, 114.1694},
	{"buenos aires", -34.6037, -58.3816},
	{"south africa", -30.5595, 22.9375}, // added for completeness
	{"washington", 38.9072, -77.0369},
	{"amsterdam", 52.3676, 4.9041},
	{"stockholm", 59.3293, 18.0686},
	{"istanbul", 41.0136, 28.9550},
	{"canberra", -35.2809, 149.1300},
	{"singapore", 1.3521, 103.8198},
	{"shanghai", 31.2304, 121.4737},
	{"beijing", 39.9042, 116.4074},
	{"brussels", 50.8503, 4.3517},
	{"taiwan", 23.6978, 120.9605},
	{"ukraine", 48.3794, 31.1656},
	{"delhi", 28.7041, 77.1025},
	{"seoul", 37.5665, 126.9780},
	{"taipei", 25.0330, 121.5654},
	{"tokyo", 35.6762, 139.6503},
	{"sydney", -33.8688, 151.2093},
	{"moscow", 55.7558, 37.6173},
	{"berlin", 52.52, 13.405},
	{"london", 51.5074, -0.1278},
	{"paris", 48.8566, 2.3522},
	{"rome", 41.9028, 12.4964},
	{"madrid", 40.4168, -3.7038},
	{"prague", 50.0755, 14.4378},
	{"vienna", 48.2082, 16.3738},
	{"warsaw", 52.2297, 21.0122},
	{"athens", 37.9839, 23.7275},
	{"lisbon", 38.7223, -9.1393},
	{"bangkok", 13.7563, 100.5018},
	{"jakarta", -6.2088, 106.8456},
	{"manila", 14.5995, 120.9842},
	{"pretoria", -25.7479, 28.2293},
	{"cairo", 30.0444, 31.2357},
	{"riyadh", 24.7136, 46.6753},
	{"tehran", 35.6892, 51.3890},
	{"ottawa", 45.4215, -75.6972},
	{"brasilia", -15.8267, -47.9218},
	// countries/regions shorter
	{"germany", 51.1657, 10.4515},
	{"france", 46.2276, 2.2137},
	{"uk", 55.3781, -3.4360},
	{"usa", 37.0902, -95.7129},
	{"russia", 61.5240, 105.3188},
	{"china", 35.8617, 104.1954},
	{"india", 20.5937, 78.9629},
	{"japan", 36.2048, 138.2529},
	{"australia", -25.2744, 133.7751},
	{"brazil", -14.2350, -51.9253},
	{"europe", 54.5260, 15.2551},
}

func init() {
	// Ensure deterministic longest-name-first order for gazetteer (no reliance on source order).
	sort.Slice(gazetteerEntries, func(i, j int) bool {
		return len(gazetteerEntries[i].name) > len(gazetteerEntries[j].name)
	})
}

// looksLikeCoord rejects obvious non-geo numbers (versions, dates, ids) that would produce bogus HasGeo.
func looksLikeCoord(a, b float64) bool {
	if a == 0 && b == 0 {
		return false
	}
	// rough sanity + reject large version-like or year-like
	if math.Abs(a) > 90 || math.Abs(b) > 180 {
		return false
	}
	if a > 100 || b > 1000 { // e.g. v2.1 or 2026
		return false
	}
	return true
}

// matchGazetteer finds the match whose name appears first (leftmost) in the text.
// This makes 'Paris and Berlin' pick Paris, 'Berlin and Paris' pick Berlin. Deterministic.
func matchGazetteer(lower string) (float64, float64, bool) {
	bestIdx := -1
	bestLat, bestLon := 0.0, 0.0
	for _, e := range gazetteerEntries {
		if idx := strings.Index(lower, e.name); idx >= 0 {
			if bestIdx == -1 || idx < bestIdx {
				bestIdx = idx
				bestLat = e.lat
				bestLon = e.lon
			}
		}
	}
	if bestIdx >= 0 {
		return bestLat, bestLon, true
	}
	return 0, 0, false
}

// extractGeoFromText: strict coords only if looksLikeCoord, then deterministic longest gazetteer match.
// No map range, no early return on first weak match. Pure + testable.
func ExtractGeoFromText(text string) (float64, float64, bool) {
	if text == "" {
		return 0, 0, false
	}
	lower := strings.ToLower(text)

	// 1) Explicit numeric patterns. Only accept if looksLikeCoord.
	reDeg := regexp.MustCompile(`(?i)(-?\d{1,3}(?:\.\d+)?)\s*°?\s*([NS])?\s*[,/ ]+\s*(-?\d{1,3}(?:\.\d+)?)\s*°?\s*([EW])?`)
	if m := reDeg.FindStringSubmatch(text); len(m) == 5 {
		lat, _ := strconv.ParseFloat(m[1], 64)
		lon, _ := strconv.ParseFloat(m[3], 64)
		if strings.EqualFold(m[2], "S") {
			lat = -lat
		}
		if strings.EqualFold(m[4], "W") {
			lon = -lon
		}
		if looksLikeCoord(lat, lon) {
			return lat, lon, true
		}
	}

	re := regexp.MustCompile(`(?i)(?:lat[:=\s]*|coordinates?[:=\s]*|position[:=\s]*|lat/lon[:=\s]*)?(-?\d{1,3}(?:\.\d+)?)\s*[,/ ]\s*(?:lon[:=\s]*)?(-?\d{1,3}(?:\.\d+)?)`)
	m := re.FindStringSubmatch(text)
	if len(m) == 3 {
		lat, err1 := strconv.ParseFloat(m[1], 64)
		lon, err2 := strconv.ParseFloat(m[2], 64)
		if err1 == nil && err2 == nil && looksLikeCoord(lat, lon) {
			return lat, lon, true
		}
	}

	// swapped detection, still guarded
	re2 := regexp.MustCompile(`(?i)(-?\d{1,3}(?:\.\d+)?)\s*[,/ ]\s*(-?\d{1,3}(?:\.\d+)?)`)
	m2 := re2.FindStringSubmatch(text)
	if len(m2) == 3 {
		a, _ := strconv.ParseFloat(m2[1], 64)
		b, _ := strconv.ParseFloat(m2[2], 64)
		if looksLikeCoord(a, b) {
			return a, b, true
		}
		if looksLikeCoord(b, a) {
			return b, a, true
		}
	}

	// 2) Deterministic gazetteer (longest first)
	if lat, lon, ok := matchGazetteer(lower); ok {
		return lat, lon, true
	}
	return 0, 0, false
}

// enrichEventGeo is THE single contract: called ONLY from parse time.
// Keeps JS thin (one isGeoEvent predicate).
func enrichEventGeo(ev *intelligence.OSINTEvent) {
	if ev == nil || ev.HasGeo {
		return
	}
	if lat, lon, ok := ExtractGeoFromText(ev.Title + " " + ev.Summary + " " + ev.URL); ok {
		ev.Lat = lat
		ev.Lon = lon
		ev.HasGeo = true
	}
}

// OSINTCollectorConfig is the persisted configuration for a feed
type OSINTCollectorConfig struct {
	Name     string                   `json:"name"`
	Type     string                   `json:"type"` // rss, earthquake-geojson, volcano-eonet
	URL      string                   `json:"url"`
	Domain   intelligence.OSINTDomain `json:"domain"`
	Enabled  bool                     `json:"enabled"`
	Priority int                      `json:"priority"` // 1=low, 5=high
}

// ─── FeedCollector Interface ──────────────────────────────────────────────────

// FeedCollector is the plugin interface for data sources
type FeedCollector interface {
	Name() string
	Domain() intelligence.OSINTDomain
	Collect(ctx context.Context) ([]intelligence.OSINTEvent, error)
}

// ─── RSS Collector ────────────────────────────────────────────────────────────

// RSSFeed is a minimal RSS/Atom parser struct
type RSSFeed struct {
	XMLName xml.Name    `xml:"rss"`
	Channel RSSChannel  `xml:"channel"`
	Entries []AtomEntry `xml:"entry"` // Atom support
}

type RSSChannel struct {
	Title string    `xml:"title"`
	Items []RSSItem `xml:"item"`
}

type RSSItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Description string `xml:"description"`
	PubDate     string `xml:"pubDate"`
	Date        string `xml:"date"`
	GUID        string `xml:"guid"`
}

type AtomEntry struct {
	Title     string   `xml:"title"`
	Link      AtomLink `xml:"link"`
	Summary   string   `xml:"summary"`
	Updated   string   `xml:"updated"`
	Published string   `xml:"published"`
	ID        string   `xml:"id"`
}

type AtomLink struct {
	Href string `xml:"href,attr"`
}

// RSSCollector fetches events from an RSS or Atom feed
type RSSCollector struct {
	cfg    OSINTCollectorConfig
	client *http.Client
}

func NewRSSCollector(cfg OSINTCollectorConfig) *RSSCollector {
	return &RSSCollector{
		cfg:    cfg,
		client: newSafeCollectorHTTPClient(),
	}
}

// ValidatePublicCollectorURL rejects non-HTTPS, private, credentialed, or non-443
// collector URLs. The URL boundary is the canonical security.ValidatePublicHTTPSURL:
// this package used to carry a second, weaker address list (loopback/private/
// link-local/multicast/unspecified only) that missed 0.0.0.0/8, 100.64/10, the
// documentation ranges, 198.18/15 and 240/4. The collectors and the browser must not be
// able to drift apart, so the canonical function is the only implementation.
//
// DNS targets are checked again in DialContext against the same canonical address
// boundary, which prevents DNS rebinding from turning a previously benign hostname into
// an internal request.
func ValidatePublicCollectorURL(raw string) error {
	return validatePublicCollectorURL(raw)
}

func validatePublicCollectorURL(raw string) error {
	return security.ValidatePublicHTTPSURL(raw)
}

// isBlockedCollectorIP reports whether ip falls outside the canonical public address
// boundary. It is the dial-time check used by NewSafePublicHTTPClient and delegates to
// security.IsPublicNetworkAddress rather than reimplementing the special-use ranges.
func isBlockedCollectorIP(ip net.IP) bool {
	address, ok := netip.AddrFromSlice(ip)
	if !ok {
		// An address that cannot be parsed must never be dialled.
		return true
	}
	return !security.IsPublicNetworkAddress(address)
}

// PublicClientOptions configures the outbound client used for public-internet reads.
//
// Every field has a safe default; a zero value yields the collector policy that the
// OSINT engine has always used. The type exists because the web-fetch capability needs
// tighter ceilings than a background collector — an operator-initiated fetch should
// give up sooner and follow fewer redirects than a scheduled harvest.
type PublicClientOptions struct {
	// MaxRedirects is the number of redirects followed before the request fails.
	MaxRedirects int
	// Timeout bounds the whole request, including redirects.
	Timeout time.Duration
	// DialTimeout bounds connection establishment per attempt.
	DialTimeout time.Duration
}

const (
	defaultPublicMaxRedirects = 3
	defaultPublicTimeout      = 15 * time.Second
	defaultPublicDialTimeout  = 8 * time.Second
)

// IsBlockedPublicAddress reports whether an address must never be dialled on behalf of
// a caller-supplied URL. Exported so the web-fetch capability can apply the same rule
// when it validates a URL before handing it to the client, rather than reimplementing
// the list and drifting from it.
func IsBlockedPublicAddress(ip net.IP) bool {
	return isBlockedCollectorIP(ip)
}

// NewSafePublicHTTPClient returns an outbound client that cannot be pointed at the
// local network.
//
// Three properties make it safe to hand a caller-supplied URL:
//
//   - every resolved address is checked against the blocked ranges before a socket is
//     opened, and the client dials the exact address that passed. Re-resolving at dial
//     time would reopen a DNS-rebinding window between the check and the connect.
//   - every redirect target is re-validated, so a public host cannot bounce the request
//     into the private network after passing the initial check.
//   - redirects are capped, so a redirect loop cannot become an infinite request.
func NewSafePublicHTTPClient(opts PublicClientOptions) *http.Client {
	maxRedirects := opts.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = defaultPublicMaxRedirects
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultPublicTimeout
	}
	dialTimeout := opts.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = defaultPublicDialTimeout
	}

	base := http.DefaultTransport.(*http.Transport).Clone()
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 20 * time.Second}
	base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errors.New("collector network target invalid")
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(ips) == 0 {
			return nil, errors.New("collector host resolution failed")
		}
		var permitted net.IP
		for _, resolved := range ips {
			if isBlockedCollectorIP(resolved.IP) {
				return nil, errors.New("collector resolved to a blocked address")
			}
			if permitted == nil {
				permitted = append(net.IP(nil), resolved.IP...)
			}
		}
		if permitted == nil {
			return nil, errors.New("collector has no permitted network address")
		}
		// Dial the exact address that passed validation. Re-resolving the host
		// here would reopen a DNS-rebinding window between check and connect.
		_, port, _ := net.SplitHostPort(address)
		return dialer.DialContext(ctx, network, net.JoinHostPort(permitted.String(), port))
	}
	return &http.Client{Timeout: timeout, Transport: base, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return errors.New("collector redirect limit reached")
		}
		return validatePublicCollectorURL(req.URL.String())
	}}
}

// newSafeCollectorHTTPClient keeps the collector policy the OSINT engine has always
// used. It delegates so the two cannot drift apart.
func newSafeCollectorHTTPClient() *http.Client {
	return NewSafePublicHTTPClient(PublicClientOptions{})
}

func (c *RSSCollector) Name() string                     { return c.cfg.Name }
func (c *RSSCollector) Domain() intelligence.OSINTDomain { return c.cfg.Domain }

func (c *RSSCollector) Collect(ctx context.Context) ([]intelligence.OSINTEvent, error) {
	if err := validatePublicCollectorURL(c.cfg.URL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.cfg.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", collectorUserAgent)
	req.Header.Set("Accept", "application/rss+xml, application/xml, text/xml, application/atom+xml")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", c.cfg.URL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("collector returned status %d", resp.StatusCode)
	}

	const maxFeedBytes = 2 * 1024 * 1024
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxFeedBytes {
		return nil, errors.New("collector response exceeds size boundary")
	}

	var events []intelligence.OSINTEvent
	bodyStr := string(body)

	// Detect Atom vs RSS
	if strings.Contains(bodyStr, "<feed") || strings.Contains(bodyStr, "xmlns=\"http://www.w3.org/2005/Atom\"") {
		events = c.parseAtom(body)
	} else {
		events = c.ParseRSS(body)
	}

	return events, nil
}

func (c *RSSCollector) ParseRSS(body []byte) []intelligence.OSINTEvent {
	var feed RSSFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		// Try with workaround for namespace issues
		cleaned := strings.ReplaceAll(string(body), " xmlns:", " xmlnsX:")
		_ = xml.Unmarshal([]byte(cleaned), &feed)
	}

	var events []intelligence.OSINTEvent
	for i, item := range feed.Channel.Items {
		if i >= 20 { // limit per feed
			break
		}
		if item.Title == "" {
			continue
		}
		ts := parseRSSDate(firstNonEmptyRSSDate(item.PubDate, item.Date))
		if ts.IsZero() {
			continue
		}
		id := hashID(c.cfg.Name + item.Link + item.Title)
		ev := intelligence.OSINTEvent{
			ID:         id,
			Title:      item.Title,
			Summary:    stripHTML(item.Description),
			Source:     feed.Channel.Title,
			SourceURL:  c.cfg.URL,
			Domain:     c.cfg.Domain,
			Timestamp:  ts,
			Confidence: 0.75,
			Status:     "raw",
			URL:        item.Link,
		}
		enrichEventGeo(&ev)
		events = append(events, ev)
	}
	return events
}
