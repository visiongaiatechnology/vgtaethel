package main

// VGT-100 FIND-001 regression: an exposed server without an operator password must not be
// claimable by the first reachable client. These tests pin the one-time setup-token boundary.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"go-aethel/security"
)

func withSetupAuth(t *testing.T) *security.ServerAuthManager {
	t.Helper()
	previousAuth := ServerAuth
	previousToken := serverSetupToken
	previousFile := serverSetupTokenFile
	t.Cleanup(func() {
		ServerAuth = previousAuth
		serverSetupTokenMutex.Lock()
		serverSetupToken = previousToken
		serverSetupTokenMutex.Unlock()
		serverSetupTokenFile = previousFile
	})

	mgr, err := security.NewServerAuthManager(filepath.Join(t.TempDir(), "server_auth.seal"), true)
	if err != nil {
		t.Fatalf("NewServerAuthManager: %v", err)
	}
	ServerAuth = mgr
	serverSetupTokenFile = filepath.Join(t.TempDir(), "server_setup_token")
	serverSetupTokenMutex.Lock()
	serverSetupToken = ""
	serverSetupTokenMutex.Unlock()
	return mgr
}

func setupRequest(remoteAddr, password, token string, headerToken string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"password": password, "setup_token": token})
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/setup", bytes.NewReader(body))
	request.RemoteAddr = remoteAddr
	if headerToken != "" {
		request.Header.Set("X-Aethel-Setup-Token", headerToken)
	}
	recorder := httptest.NewRecorder()
	handleAuthSetup(recorder, request)
	return recorder
}

func TestServerSetupFromRemoteRequiresOneTimeToken(t *testing.T) {
	mgr := withSetupAuth(t)
	serverSetupTokenMutex.Lock()
	serverSetupToken = "correct-one-time-token"
	serverSetupTokenMutex.Unlock()

	if recorder := setupRequest("203.0.113.9:5555", "Aethel-Server-Password-2026!", "", ""); recorder.Code != http.StatusForbidden {
		t.Fatalf("remote setup without token returned %d, want 403: %s", recorder.Code, recorder.Body.String())
	}
	if mgr.IsConfigured() {
		t.Fatal("remote request without a token configured the server password")
	}
	if recorder := setupRequest("203.0.113.9:5555", "Aethel-Server-Password-2026!", "wrong-token", ""); recorder.Code != http.StatusForbidden {
		t.Fatalf("remote setup with wrong token returned %d, want 403", recorder.Code)
	}
	if mgr.IsConfigured() {
		t.Fatal("remote request with a wrong token configured the server password")
	}
	if recorder := setupRequest("203.0.113.9:5555", "Aethel-Server-Password-2026!", "", "correct-one-time-token"); recorder.Code != http.StatusOK {
		t.Fatalf("remote setup with the correct token returned %d, want 200: %s", recorder.Code, recorder.Body.String())
	}
	if !mgr.IsConfigured() {
		t.Fatal("the correct one-time token did not configure the server password")
	}
	serverSetupTokenMutex.Lock()
	remaining := serverSetupToken
	serverSetupTokenMutex.Unlock()
	if remaining != "" {
		t.Fatal("the one-time setup token was not cleared after a successful setup")
	}
}

func TestServerSetupFromLoopbackDoesNotNeedTheToken(t *testing.T) {
	mgr := withSetupAuth(t)
	serverSetupTokenMutex.Lock()
	serverSetupToken = "server-side-token"
	serverSetupTokenMutex.Unlock()

	if recorder := setupRequest("127.0.0.1:4444", "Aethel-Server-Password-2026!", "", ""); recorder.Code != http.StatusOK {
		t.Fatalf("loopback setup returned %d, want 200: %s", recorder.Code, recorder.Body.String())
	}
	if !mgr.IsConfigured() {
		t.Fatal("loopback setup did not configure the server password")
	}
}

func TestPrepareServerSetupToken(t *testing.T) {
	mgr := withSetupAuth(t)
	if defaultLinuxBindAddr != "127.0.0.1:8080" {
		t.Fatalf("the Linux default bind is not loopback: %s", defaultLinuxBindAddr)
	}

	prepareServerSetupToken("127.0.0.1:8080")
	serverSetupTokenMutex.Lock()
	loopbackToken := serverSetupToken
	serverSetupTokenMutex.Unlock()
	if loopbackToken != "" {
		t.Fatal("a loopback-only server generated a setup token that no remote client could use")
	}

	prepareServerSetupToken("0.0.0.0:8080")
	serverSetupTokenMutex.Lock()
	token := serverSetupToken
	serverSetupTokenMutex.Unlock()
	if token == "" {
		t.Fatal("an exposed server did not generate a one-time setup token")
	}
	info, err := os.Stat(serverSetupTokenFile)
	if err != nil {
		t.Fatalf("setup token file was not written: %v", err)
	}
	// Windows reports synthetic POSIX bits and does not enforce 0600 through os.Chmod; the
	// ACL boundary comes from the per-user workspace directory. Unix must enforce the bits.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("setup token file permissions = %o, want 600", info.Mode().Perm())
	}
	content, err := os.ReadFile(serverSetupTokenFile)
	if err != nil {
		t.Fatalf("read setup token file: %v", err)
	}
	if len(bytes.TrimSpace(content)) != len(token) {
		t.Fatal("setup token file does not contain the generated token")
	}
	clearServerSetupToken()
	serverSetupTokenMutex.Lock()
	cleared := serverSetupToken
	serverSetupTokenMutex.Unlock()
	if cleared != "" {
		t.Fatal("clearServerSetupToken did not clear the token")
	}
	if _, err := os.Stat(serverSetupTokenFile); !os.IsNotExist(err) {
		t.Fatal("clearServerSetupToken did not remove the token file")
	}

	if mgr == nil {
		t.Fatal("auth manager is nil")
	}
}
