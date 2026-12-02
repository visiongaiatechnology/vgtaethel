// STATUS: DIAMANT VGT SUPREME
package testnet

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestTheGuardBlocksAProviderHost proves the guard refuses a real, billable endpoint.
func TestTheGuardBlocksAProviderHost(t *testing.T) {
	restore := Install()
	defer restore()
	for _, host := range []string{
		"https://api.openai.com/v1/chat/completions",
		"https://api.deepseek.com/chat/completions",
		"https://api.groq.com/openai/v1/chat/completions",
		"https://generativelanguage.googleapis.com/v1beta/models",
	} {
		request, err := http.NewRequest(http.MethodPost, host, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := http.DefaultClient.Do(request); err == nil {
			t.Errorf("the guard allowed an outbound request to %s", host)
		}
	}
}

// TestTheGuardAllowsLoopback proves the guard does not break the tests that need a local
// server, which is the reason it is not a blanket ban.
func TestTheGuardAllowsLoopback(t *testing.T) {
	restore := Install()
	defer restore()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()
	response, err := http.DefaultClient.Get(server.URL)
	if err != nil {
		t.Fatalf("the guard blocked a loopback server: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("loopback server returned %d", response.StatusCode)
	}
}

// TestTheGuardReportsItsInstallation checks the assertion other packages can use.
func TestTheGuardReportsItsInstallation(t *testing.T) {
	restore := Install()
	defer restore()
	VerifyInstallation(t)
	restore()
	// Restoring twice must be harmless, because a package may install it in TestMain and
	// a test may install it again to assert on it.
	restore()
}

// TestTheGuardNamesTheReason pins the message an operator sees, so a blocked call is
// self-explaining rather than a bare connection refusal.
func TestTheGuardNamesTheReason(t *testing.T) {
	restore := Install()
	defer restore()
	request, err := http.NewRequest(http.MethodGet, "https://api.openai.com/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, requestErr := http.DefaultClient.Do(request)
	if requestErr == nil {
		t.Fatal("the guard allowed the request")
	}
	message := requestErr.Error()
	for _, expected := range []string{"testnet", "api.openai.com", "money"} {
		if !strings.Contains(message, expected) {
			t.Errorf("the refusal message does not mention %q: %s", expected, message)
		}
	}
}
