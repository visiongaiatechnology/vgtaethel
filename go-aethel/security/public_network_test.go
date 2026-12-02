package security

import (
	"context"
	"net/netip"
	"strings"
	"testing"
)

// specialUseAddresses is the canonical negative corpus: one address per special-use
// range that must never be dialled on behalf of a caller-supplied URL. It is the same
// corpus the OSINT and web-fetch tests use, so a divergence between paths shows up as a
// failure in one of them instead of as a silently weaker boundary.
var specialUseAddresses = []string{
	"0.1.2.3",          // 0.0.0.0/8 "this network"
	"100.64.0.1",       // 100.64/10 carrier-grade NAT (lower boundary)
	"100.127.255.254",  // 100.64/10 carrier-grade NAT (upper boundary)
	"192.0.0.1",        // 192.0.0/24 IETF protocol assignments
	"192.0.2.1",        // 192.0.2/24 TEST-NET-1
	"198.18.0.1",       // 198.18/15 benchmarking (lower boundary)
	"198.19.255.254",   // 198.18/15 benchmarking (upper boundary)
	"198.51.100.1",     // 198.51.100/24 TEST-NET-2
	"203.0.113.1",      // 203.0.113/24 TEST-NET-3
	"224.0.0.1",        // 224/4 multicast
	"240.0.0.1",        // 240/4 reserved (lower boundary)
	"255.255.255.255",  // 240/4 reserved (broadcast)
	"0.0.0.0",          // unspecified
	"127.0.0.1",        // loopback
	"10.1.2.3",         // RFC1918
	"172.16.0.1",       // RFC1918
	"192.168.0.1",      // RFC1918
	"169.254.169.254",  // link-local metadata endpoint
	"::1",              // IPv6 loopback
	"::",               // IPv6 unspecified
	"fe80::1",          // IPv6 link-local
	"fc00::1",          // IPv6 unique-local
	"ff02::1",          // IPv6 multicast
	"2001:db8::1",      // IPv6 documentation range
	"::ffff:127.0.0.1", // IPv4-mapped loopback
}

// publicAddresses are ordinary global-unicast addresses that must stay usable. A
// validator that refuses everything would pass every negative test and break the
// product; this corpus keeps the other direction honest.
var publicAddresses = []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:4700:4700::1111"}

// TestIsPublicNetworkAddressRefusesEverySpecialUseRange pins the canonical boundary
// itself. Every public-internet path delegates here, so a gap in this table is a gap in
// the browser resolver, the OSINT collectors and web fetch at the same time.
func TestIsPublicNetworkAddressRefusesEverySpecialUseRange(t *testing.T) {
	t.Parallel()
	for _, raw := range specialUseAddresses {
		if IsPublicNetworkAddress(netip.MustParseAddr(raw)) {
			t.Errorf("%s is treated as a public network address; it must be blocked", raw)
		}
	}
}

func TestIsPublicNetworkAddressAcceptsGlobalUnicast(t *testing.T) {
	t.Parallel()
	for _, raw := range publicAddresses {
		if !IsPublicNetworkAddress(netip.MustParseAddr(raw)) {
			t.Errorf("%s is a public address but was refused", raw)
		}
	}
}

// TestResolvePublicHTTPSDestinationRefusesEverySpecialUseRange covers the browser
// resolve path: every special-use literal must be rejected before any DNS lookup or
// Chromium launch. The audit's FIND-008 named the browser path as the stronger boundary,
// so this test keeps it strong after the unification.
func TestResolvePublicHTTPSDestinationRefusesEverySpecialUseRange(t *testing.T) {
	t.Parallel()
	for _, raw := range specialUseAddresses {
		target := "https://" + raw + "/"
		if strings.Contains(raw, ":") {
			target = "https://[" + raw + "]/"
		}
		if _, err := ResolvePublicHTTPSDestination(context.Background(), target); err == nil {
			t.Errorf("special-use target %s was resolved; it must be refused", target)
		}
	}
}

// TestValidatePublicHTTPSURLRefusesEverySpecialUseRange covers the URL-level entry point
// the collectors and web fetch share, so a literal address cannot slip past the browser
// check while being accepted by an HTTP client.
func TestValidatePublicHTTPSURLRefusesEverySpecialUseRange(t *testing.T) {
	t.Parallel()
	for _, raw := range specialUseAddresses {
		target := "https://" + raw + "/"
		if strings.Contains(raw, ":") {
			target = "https://[" + raw + "]/"
		}
		if err := ValidatePublicHTTPSURL(target); err == nil {
			t.Errorf("special-use target %s was accepted; it must be refused", target)
		}
	}
}

func TestResolvePublicHTTPSDestinationRejectsLocalAndAmbiguousTargets(t *testing.T) {
	t.Parallel()
	invalid := []string{
		"http://example.com",
		"https://user:secret@example.com",
		"https://localhost/admin",
		"https://127.0.0.1/admin",
		"https://[::1]/admin",
		"https://100.64.0.1/",
		"https://192.0.2.1/",
		"https://bad_host.example/",
		"https://example.com:8443/",
	}
	for _, raw := range invalid {
		if _, err := ResolvePublicHTTPSDestination(context.Background(), raw); err == nil {
			t.Errorf("unsafe target accepted: %s", raw)
		}
	}
}

func TestResolvePublicHTTPSDestinationPinsLiteralPublicAddress(t *testing.T) {
	t.Parallel()
	target, err := ResolvePublicHTTPSDestination(context.Background(), "https://1.1.1.1/path#fragment")
	if err != nil {
		t.Fatal(err)
	}
	if target.URL != "https://1.1.1.1/path" || target.Address.String() != "1.1.1.1" {
		t.Fatalf("unexpected canonical target: %+v", target)
	}
	rules := ChromiumHostResolverRules(target)
	if rules != "MAP 1.1.1.1 1.1.1.1, MAP * ~NOTFOUND" || strings.ContainsAny(rules, "\r\n") {
		t.Fatalf("unexpected resolver rules: %q", rules)
	}
}

func TestResolvePublicHTTPSDestinationPreservesIPv6URLBrackets(t *testing.T) {
	t.Parallel()
	target, err := ResolvePublicHTTPSDestination(context.Background(), "https://[2606:4700:4700::1111]/dns-query")
	if err != nil {
		t.Fatal(err)
	}
	if target.URL != "https://[2606:4700:4700::1111]/dns-query" {
		t.Fatalf("IPv6 URL was corrupted: %q", target.URL)
	}
	if rules := ChromiumHostResolverRules(target); rules != "MAP [2606:4700:4700::1111] [2606:4700:4700::1111], MAP * ~NOTFOUND" {
		t.Fatalf("unexpected IPv6 resolver rules: %q", rules)
	}
}

func TestValidatePublicHTTPSURLAcceptsPublicHTTPS(t *testing.T) {
	t.Parallel()
	for _, target := range []string{
		"https://example.com/",
		"https://example.com",
		"https://docs.example.com/guide/start?q=1#top",
		"https://example.com:443/path",
		"https://93.184.216.34/",
	} {
		if err := ValidatePublicHTTPSURL(target); err != nil {
			t.Errorf("%s was refused: %v", target, err)
		}
	}
}
