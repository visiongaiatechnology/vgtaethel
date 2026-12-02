package security

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// PublicHTTPSDestination is a canonical HTTPS target whose complete DNS answer
// set was checked before one address was selected for a pinned connection.
type PublicHTTPSDestination struct {
	URL      string
	Hostname string
	Address  netip.Addr
}

// nonPublicNetworkPrefixes are the special-use ranges that netip's convenience
// predicates do not classify as private, loopback or link-local but that must never be
// dialled on behalf of a caller-supplied URL: "this network", carrier-grade NAT,
// IETF protocol assignments, the three documentation ranges, the benchmarking range,
// multicast, the reserved 240/4 block and the IPv6 documentation range.
//
// This list is the single canonical address policy. Every public-internet path
// (browser resolver, OSINT collectors, web fetch) must reach it through
// IsPublicNetworkAddress rather than keeping a second, weaker copy.
var nonPublicNetworkPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"),
}

// IsPublicNetworkAddress reports whether address is a globally routable unicast
// address that may be dialled on behalf of a caller-supplied URL.
//
// It is the canonical boundary for the browser resolver, the OSINT collectors and the
// web-fetch capability. A name that resolves to a mixed answer set is rejected by the
// callers that resolve names, because one blocked address anywhere in the answer set is
// enough to reach the wrong network. An IPv4-mapped IPv6 address is judged as its IPv4
// form, so ::ffff:127.0.0.1 is refused like 127.0.0.1.
func IsPublicNetworkAddress(address netip.Addr) bool {
	address = address.Unmap()
	if !address.IsValid() || !address.IsGlobalUnicast() || address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() || address.IsMulticast() || address.IsUnspecified() {
		return false
	}
	for _, prefix := range nonPublicNetworkPrefixes {
		if prefix.Contains(address) {
			return false
		}
	}
	return true
}

func isCanonicalDNSHostname(host string) bool {
	if host == "" || len(host) > 253 || strings.HasSuffix(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, char := range label {
			if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '-' {
				return false
			}
		}
	}
	return true
}

// parsePublicHTTPSURL applies the URL-level boundary shared by the browser resolver,
// the OSINT collectors and web fetch: HTTPS only, no credentials, port 443 only, and a
// host that is either a public address literal or a canonical DNS name that is not a
// loopback/mDNS alias.
//
// It deliberately does not resolve DNS. A caller that will open a socket must resolve
// the host itself and check every answer with IsPublicNetworkAddress; the collector
// client does this in DialContext and pins the connection to the address that passed.
func parsePublicHTTPSURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
		return nil, errors.New("target must be a public HTTPS URL without credentials")
	}
	if parsed.Port() != "" && parsed.Port() != "443" {
		return nil, errors.New("target port is not permitted")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return nil, errors.New("target hostname is not permitted")
	}
	if literal, parseErr := netip.ParseAddr(host); parseErr == nil {
		if !IsPublicNetworkAddress(literal) {
			return nil, errors.New("target address is not permitted")
		}
	} else if !isCanonicalDNSHostname(host) {
		return nil, errors.New("target hostname is invalid")
	}
	return parsed, nil
}

// ValidatePublicHTTPSURL is the canonical URL-level boundary for a caller-supplied
// public-internet target. It rejects non-HTTPS schemes, credentials, non-443 ports,
// loopback/mDNS aliases and non-public address literals.
//
// It does not resolve DNS: callers that open a socket must still check every resolved
// address (and every redirect target) against IsPublicNetworkAddress. osint's collector
// client does both and pins the dial to the checked address.
func ValidatePublicHTTPSURL(raw string) error {
	_, err := parsePublicHTTPSURL(raw)
	return err
}

// ResolvePublicHTTPSDestination rejects local, private, special-use and mixed
// DNS answer sets. The caller must pin its connection to Address; resolving the
// hostname a second time would reopen a DNS-rebinding window.
func ResolvePublicHTTPSDestination(ctx context.Context, raw string) (PublicHTTPSDestination, error) {
	parsed, err := parsePublicHTTPSURL(raw)
	if err != nil {
		return PublicHTTPSDestination{}, err
	}
	if parsed.Fragment != "" {
		parsed.Fragment = ""
	}
	host := strings.ToLower(parsed.Hostname())

	var addresses []netip.Addr
	if literal, parseErr := netip.ParseAddr(host); parseErr == nil {
		addresses = []netip.Addr{literal.Unmap()}
	} else {
		resolved, lookupErr := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if lookupErr != nil || len(resolved) == 0 {
			return PublicHTTPSDestination{}, errors.New("target hostname resolution failed")
		}
		addresses = resolved
	}

	var selected netip.Addr
	for _, address := range addresses {
		address = address.Unmap()
		if !IsPublicNetworkAddress(address) {
			return PublicHTTPSDestination{}, errors.New("target resolved to a blocked address")
		}
		if !selected.IsValid() || (!selected.Is4() && address.Is4()) {
			selected = address
		}
	}
	if !selected.IsValid() {
		return PublicHTTPSDestination{}, errors.New("target has no permitted network address")
	}

	if selected.Is6() && strings.Contains(host, ":") {
		parsed.Host = "[" + host + "]"
	} else {
		parsed.Host = host
	}
	return PublicHTTPSDestination{URL: parsed.String(), Hostname: host, Address: selected}, nil
}

// ChromiumHostResolverRules pins the permitted origin and denies resolution
// for every other host, including redirect and subresource targets.
func ChromiumHostResolverRules(target PublicHTTPSDestination) string {
	host := target.Hostname
	address := target.Address.String()
	if target.Address.Is6() {
		address = "[" + address + "]"
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	}
	return "MAP " + host + " " + address + ", MAP * ~NOTFOUND"
}
