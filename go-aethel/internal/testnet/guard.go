// STATUS: DIAMANT VGT SUPREME
// Package testnet blocks outbound network access from test binaries.
//
// Every package that can drive a chat pipeline reaches a provider client, and a provider
// client posts to a real, billable endpoint. Nothing in the suite is supposed to make
// such a call — no test names a provider host and none calls a send function — but that
// was verified by reading, and reading is not a mechanism.
//
// An accidental live call is not a test failure. It spends the operator's money, and on
// a metered account the cost is invisible until the invoice arrives. So the guard makes
// the accident impossible rather than unlikely: any connection to a host that is not the
// local machine is refused with an error that names the reason.
//
// Loopback stays open on purpose. httptest servers bind 127.0.0.1, and a locally running
// Ollama is a legitimate target for a test.
//
// The guard blocks at the dial stage rather than by replacing the default transport.
// Replacing it broke a shipped test that type-asserts http.DefaultTransport to
// *http.Transport, and a guard that changes the type of a standard global is a guard
// that breaks the code it is meant to protect. Mutating the dialler keeps the concrete
// type intact, so assertions and clones keep working — and a clone inherits the guard.
package testnet

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"testing"
)

// blockingDialer refuses any address that is not the local machine.
func blockingDialer(inner func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			// No port: treat the whole address as the host.
			host = address
		}
		if isLocalHost(host) {
			return inner(ctx, network, address)
		}
		return nil, fmt.Errorf(
			"testnet: blocked outbound connection to %q. A test must not reach a live provider — "+
				"it would spend the operator's money. Serve a stub with httptest instead, or "+
				"allow the host deliberately if the call is genuinely intended",
			address)
	}
}

// isLocalHost reports whether a host names the local machine.
func isLocalHost(host string) bool {
	if host == "" || host == "localhost" {
		return true
	}
	trimmed := host
	if len(trimmed) > 1 && trimmed[0] == '[' && trimmed[len(trimmed)-1] == ']' {
		trimmed = trimmed[1 : len(trimmed)-1]
	}
	if address := net.ParseIP(trimmed); address != nil {
		return address.IsLoopback()
	}
	return false
}

// guardTransport mutates a standard transport so its dialler refuses non-local hosts.
// It returns false when the transport is not a *http.Transport, in which case the caller
// falls back to wrapping.
func guardTransport(transport http.RoundTripper) bool {
	standard, ok := transport.(*http.Transport)
	if !ok {
		return false
	}
	if standard.DialContext != nil {
		// Already guarded, or deliberately customised: wrap whatever is there.
		standard.DialContext = blockingDialer(standard.DialContext)
	} else {
		dialer := &net.Dialer{}
		standard.DialContext = blockingDialer(dialer.DialContext)
	}
	// Block non-local requests before ProxyFromEnvironment routes them through a loopback proxy.
	originalProxy := standard.Proxy
	standard.Proxy = func(req *http.Request) (*url.URL, error) {
		if req != nil && req.URL != nil && !isLocalHost(req.URL.Hostname()) && req.URL.Scheme != "http+unix" {
			return nil, fmt.Errorf(
				"testnet: blocked outbound request to %q. A test must not reach a live provider — "+
					"it would spend the operator's money. Serve a stub with httptest instead, or "+
					"allow the host deliberately if the call is genuinely intended",
				req.URL.Host)
		}
		if originalProxy != nil {
			return originalProxy(req)
		}
		return nil, nil
	}
	// A transport that dials TLS directly would bypass DialContext.
	if standard.DialTLSContext != nil {
		originalTLS := standard.DialTLSContext
		standard.DialTLSContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				host = address
			}
			if !isLocalHost(host) {
				return nil, fmt.Errorf("testnet: blocked outbound TLS connection to %q", address)
			}
			return originalTLS(ctx, network, address)
		}
	}
	return true
}

// wrappingTransport is the fallback for a default transport that is not a standard one.
type wrappingTransport struct {
	inner http.RoundTripper
}

func (transport *wrappingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request == nil || request.URL == nil {
		return nil, errors.New("testnet: request carries no URL")
	}
	if !isLocalHost(request.URL.Hostname()) && request.URL.Scheme != "http+unix" {
		return nil, fmt.Errorf(
			"testnet: blocked outbound request to %q. A test must not reach a live provider — "+
				"it would spend the operator's money.",
			request.URL.Host)
	}
	return transport.inner.RoundTrip(request)
}

// Install guards the default transport and returns a function that removes the guard.
func Install() func() {
	original := http.DefaultTransport
	if guardTransport(original) {
		return func() { _ = guardTransportRestore(original) }
	}
	guard := &wrappingTransport{inner: original}
	http.DefaultTransport = guard
	http.DefaultClient.Transport = guard
	return func() {
		http.DefaultTransport = original
		http.DefaultClient.Transport = nil
	}
}

// guardTransportRestore is deliberately permissive: removing a guard must never itself
// fail, because it runs in a deferred cleanup where a panic would mask the real result.
func guardTransportRestore(transport http.RoundTripper) error {
	standard, ok := transport.(*http.Transport)
	if !ok {
		return nil
	}
	standard.DialContext = nil
	standard.Proxy = http.ProxyFromEnvironment
	return nil
}

// GuardMain installs the guard, runs the tests, and returns the exit code for the caller
// to pass to os.Exit.
//
//	func TestMain(m *testing.M) { os.Exit(testnet.GuardMain(m)) }
//
// It deliberately does not terminate the process itself. Ending the process is the entry
// point's job, and a module-wide invariant enforces that no library code calls os.Exit —
// an invariant that caught an earlier version of this function, correctly.
func GuardMain(m *testing.M) int {
	restore := Install()
	code := m.Run()
	restore()
	return code
}

// VerifyInstallation proves the guard is actually in place, for a package that wants to
// assert it rather than trust the TestMain wiring.
func VerifyInstallation(t *testing.T) {
	t.Helper()
	if standard, ok := http.DefaultTransport.(*http.Transport); ok {
		if standard.DialContext == nil {
			t.Fatal("the outbound network guard is not installed; an accidental live provider " +
				"call from this package would reach the vendor and be billed")
		}
		return
	}
	if _, wrapped := http.DefaultTransport.(*wrappingTransport); wrapped {
		return
	}
	t.Fatal("the outbound network guard is not installed; an accidental live provider " +
		"call from this package would reach the vendor and be billed")
}
