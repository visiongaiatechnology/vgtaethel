package main

// STATUS: DIAMANT VGT SUPREME

import "testing"

// TestBindAddressExposureClassification covers the rule that decides how loudly the
// missing-password notice is stated.
//
// The notice used to be unconditional, which meant a server reachable only from this
// machine carried the same warning marker as one exposed to a network. A warning that
// is always present is a warning nobody reads, and the case that actually deserves
// attention becomes indistinguishable from the harmless one.
func TestBindAddressExposureClassification(t *testing.T) {
	cases := map[string]struct {
		addr     string
		loopback bool
	}{
		"ipv4 loopback":         {"127.0.0.1:8080", true},
		"localhost by name":     {"localhost:8080", true},
		"ipv6 loopback":         {"[::1]:8080", true},
		"ipv4 loopback no port": {"127.0.0.1", true},
		"all interfaces":        {"0.0.0.0:8080", false},
		"port only":             {":8080", false},
		"private network":       {"192.168.1.5:8080", false},
		"private ten range":     {"10.0.0.1:9000", false},
		"resolvable hostname":   {"example.com:8080", false},
		"empty":                 {"", false},
		"whitespace":            {"   ", false},
		"ipv6 all":              {"[::]:8080", false},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			if got := bindAddrIsLoopback(testCase.addr); got != testCase.loopback {
				t.Errorf("bindAddrIsLoopback(%q) = %v, want %v", testCase.addr, got, testCase.loopback)
			}
		})
	}
}
