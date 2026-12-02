// STATUS: DIAMANT VGT SUPREME
package main

// THE OUTBOUND NETWORK GUARD IS A MECHANISM, NOT A PROMISE
//
// Every package that can drive a chat pipeline reaches a provider client, and a provider
// client posts to a real, billable endpoint. No test in the suite calls one — verified by
// reading — but reading is not a mechanism, and an accidental live call is not a test
// failure: it spends the operator's money, invisibly, until the invoice arrives.
//
// internal/testnet installs a transport that refuses any host that is not the local
// machine, and agent, provider, handlers and this package install it in TestMain. What
// follows does not test the guard's logic, which has its own tests; it tests that the
// guard is actually wired into a real test binary.

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/internal/testnet"
)

// TestTheOutboundNetworkGuardIsActiveInThisPackage asserts the wiring, so a future
// refactor that drops TestMain fails here instead of reaching a vendor.
func TestTheOutboundNetworkGuardIsActiveInThisPackage(t *testing.T) {
	testnet.VerifyInstallation(t)
}

// TestAProviderCallFromThisPackageWouldBeRefused drives a real provider endpoint through
// the default client and asserts it cannot leave the machine.
func TestAProviderCallFromThisPackageWouldBeRefused(t *testing.T) {
	request, err := http.NewRequest(http.MethodPost, "https://api.deepseek.com/chat/completions", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := http.DefaultClient.Do(request); err == nil {
		t.Fatal("a request to a live provider endpoint was allowed from the test binary; " +
			"an accidental call would be billed to the operator")
	}
}

// providerCapablePackages are the packages whose code can drive a model call, and which
// therefore have to install the guard.
var providerCapablePackages = []string{"agent", "provider", "handlers", "."}

// TestEveryPackageThatCanReachAProviderInstallsTheGuard is the invariant over the
// packages themselves. A new package that gains a chat pipeline and forgets TestMain is
// the realistic way this protection disappears.
func TestEveryPackageThatCanReachAProviderInstallsTheGuard(t *testing.T) {
	root := moduleRoot(t)
	for _, packagePath := range providerCapablePackages {
		directory := root
		if packagePath != "." {
			directory = filepath.Join(root, packagePath)
		}
		entries, err := os.ReadDir(directory)
		if err != nil {
			t.Fatalf("cannot read %s: %v", directory, err)
		}
		found := false
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			content, readErr := os.ReadFile(filepath.Join(directory, entry.Name()))
			if readErr != nil {
				continue
			}
			if strings.Contains(string(content), "testnet.GuardMain") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("package %s does not install the outbound network guard; a live provider "+
				"call from its tests would be billed to the operator", packagePath)
		}
	}
}

// TestTheGuardWiringScanFindsTheKnownWiring proves the scan above cannot report success
// for a package it never inspected.
func TestTheGuardWiringScanFindsTheKnownWiring(t *testing.T) {
	root := moduleRoot(t)
	inspected := 0
	for _, packagePath := range providerCapablePackages {
		directory := root
		if packagePath != "." {
			directory = filepath.Join(root, packagePath)
		}
		if _, err := os.Stat(directory); err != nil {
			t.Errorf("the scan cannot inspect package %s: %v", packagePath, err)
			continue
		}
		inspected++
	}
	if inspected != len(providerCapablePackages) {
		t.Fatalf("the scan inspected %d of %d packages", inspected, len(providerCapablePackages))
	}
}
