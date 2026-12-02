package osint

import (
	"context"
	"net"
	"strings"
	"testing"
)

// specialUseCollectorHosts is the negative corpus FIND-008 requires on the collector
// path. Before the unification isBlockedCollectorIP only knew loopback/private/
// link-local/multicast/unspecified, so the ranges below (0.0.0.0/8, 100.64/10, the
// documentation nets, 198.18/15, 240/4) were accepted by the feed validator even though
// the browser resolver refused them.
var specialUseCollectorHosts = []string{
	"0.1.2.3",
	"100.64.0.1",
	"100.127.255.254",
	"192.0.0.1",
	"192.0.2.1",
	"198.18.0.1",
	"198.19.255.254",
	"198.51.100.1",
	"203.0.113.1",
	"224.0.0.1",
	"240.0.0.1",
	"255.255.255.255",
	"0.0.0.0",
	"127.0.0.1",
	"10.1.2.3",
	"172.16.0.1",
	"192.168.0.1",
	"169.254.169.254",
	"::1",
	"::",
	"fe80::1",
	"fc00::1",
	"ff02::1",
	"2001:db8::1",
	"::ffff:127.0.0.1",
}

func specialUseCollectorURLs() []string {
	urls := make([]string, 0, len(specialUseCollectorHosts))
	for _, host := range specialUseCollectorHosts {
		if strings.Contains(host, ":") {
			urls = append(urls, "https://["+host+"]/feed.xml")
			continue
		}
		urls = append(urls, "https://"+host+"/feed.xml")
	}
	return urls
}

// TestCollectorURLValidationRefusesEverySpecialUseRange covers the osint feed path.
func TestCollectorURLValidationRefusesEverySpecialUseRange(t *testing.T) {
	for _, target := range specialUseCollectorURLs() {
		if err := ValidatePublicCollectorURL(target); err == nil {
			t.Errorf("collector URL %s was accepted; it must be refused", target)
		}
	}
}

// TestCollectorURLValidationAcceptsPublicHTTPS guards the other direction: a validator
// that refuses everything would pass the negative test and break every configured feed.
func TestCollectorURLValidationAcceptsPublicHTTPS(t *testing.T) {
	for _, target := range []string{
		"https://feeds.example.com/news.xml",
		"https://www.tagesschau.de/xml/rss2",
		"https://93.184.216.34/feed.xml",
	} {
		if err := ValidatePublicCollectorURL(target); err != nil {
			t.Errorf("%s was refused: %v", target, err)
		}
	}
}

// TestBlockedCollectorAddressUsesCanonicalBoundary pins the dial-time predicate to the
// canonical security boundary. NewSafePublicHTTPClient checks every resolved address with
// IsBlockedPublicAddress before it opens a socket, so this function is the DNS-rebinding
// half of the collector guard.
func TestBlockedCollectorAddressUsesCanonicalBoundary(t *testing.T) {
	for _, raw := range specialUseCollectorHosts {
		if !IsBlockedPublicAddress(net.ParseIP(raw)) {
			t.Errorf("resolved address %s is not blocked by the collector dial guard", raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		if IsBlockedPublicAddress(net.ParseIP(raw)) {
			t.Errorf("public address %s is blocked by the collector dial guard", raw)
		}
	}
	// An unparseable slice must fail closed: it cannot be proven public.
	if !IsBlockedPublicAddress(net.IP{0x01, 0x02}) {
		t.Error("a malformed net.IP was treated as dialable")
	}
}

// TestRSSCollectorRefusesSpecialUseFeedBeforeRequest drives the collector entry point
// itself. Collect validates before it constructs a request, so no socket is opened and
// the special-use range cannot reach the network stack.
func TestRSSCollectorRefusesSpecialUseFeedBeforeRequest(t *testing.T) {
	for _, target := range specialUseCollectorURLs() {
		collector := NewRSSCollector(OSINTCollectorConfig{Name: "special-use", URL: target})
		if _, err := collector.Collect(context.Background()); err == nil {
			t.Errorf("RSS collector accepted special-use target %s", target)
		}
	}
}
