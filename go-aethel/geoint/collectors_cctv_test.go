package geoint

// STATUS: DIAMANT VGT SUPREME

import (
	"net"
	"net/url"
	"testing"
)

func TestValidateCameraFrameURLUsesStrictAllowlist(t *testing.T) {
	allowed, _ := url.Parse("https://cwwp2.dot.ca.gov/data/d4/cctv/image/example.jpg")
	if err := validateCameraFrameURL(allowed); err != nil {
		t.Fatalf("expected built-in camera host to be accepted: %v", err)
	}
	rejected := []string{
		"http://127.0.0.1/admin", "http://169.254.169.254/latest/meta-data", "file:///etc/passwd",
		"https://user:pass@cwwp2.dot.ca.gov/frame.jpg", "https://cwwp2.dot.ca.gov:8443/frame.jpg",
		"https://cwwp2.dot.ca.gov.evil.example/frame.jpg",
	}
	for _, raw := range rejected {
		candidate, _ := url.Parse(raw)
		if err := validateCameraFrameURL(candidate); err == nil {
			t.Fatalf("expected URL to be rejected: %s", raw)
		}
	}
}

// specialUseCameraAddresses is the same corpus the canonical boundary and the
// webfetch/osint tests use: one address per special-use range plus the netip
// convenience classes. Before FIND-008 was closed this path still used a local
// loopback/private/link-local/multicast list, so the first twelve entries were dialable
// for a CCTV host even though the browser refused them.
var specialUseCameraAddresses = []string{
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
	"10.0.0.1",         // RFC1918
	"172.16.0.1",       // RFC1918
	"192.168.1.1",      // RFC1918
	"169.254.169.254",  // link-local metadata endpoint
	"::1",              // IPv6 loopback
	"::",               // IPv6 unspecified
	"fe80::1",          // IPv6 link-local
	"fc00::1",          // IPv6 unique-local
	"ff02::1",          // IPv6 multicast
	"2001:db8::1",      // IPv6 documentation range
	"::ffff:127.0.0.1", // IPv4-mapped loopback
}

func TestIsPublicCameraIPRejectsEverySpecialUseRange(t *testing.T) {
	for _, raw := range specialUseCameraAddresses {
		if isPublicCameraIP(net.ParseIP(raw)) {
			t.Errorf("expected special-use address to be rejected: %s", raw)
		}
	}
}

func TestIsPublicCameraIPAcceptsPublicAddresses(t *testing.T) {
	for _, raw := range []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:4700:4700::1111"} {
		if !isPublicCameraIP(net.ParseIP(raw)) {
			t.Errorf("expected public address to be accepted: %s", raw)
		}
	}
}

func TestIsPublicCameraIPFailsClosedOnUnparseableInput(t *testing.T) {
	for name, value := range map[string]net.IP{
		"nil":       nil,
		"empty":     net.ParseIP(""),
		"two bytes": {0x01, 0x02},
	} {
		if isPublicCameraIP(value) {
			t.Errorf("%s input was treated as dialable; the dial guard must fail closed", name)
		}
	}
}

func TestCameraImageTypeAllowlist(t *testing.T) {
	for _, allowed := range []string{"image/jpeg", "image/png", "image/gif", "image/webp"} {
		if !isAllowedCameraImageType(allowed) {
			t.Fatalf("expected %s to be accepted", allowed)
		}
	}
	for _, rejected := range []string{"text/html", "image/svg+xml", "application/octet-stream"} {
		if isAllowedCameraImageType(rejected) {
			t.Fatalf("expected %s to be rejected", rejected)
		}
	}
}
