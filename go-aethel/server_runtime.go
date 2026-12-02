// STATUS: DIAMANT VGT SUPREME
package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"go-aethel/security"
)

const (
	// The default is loopback-only: a headless server must be exposed deliberately via
	// AETHEL_BIND_ADDR, not by merely starting it. A non-loopback bind is additionally
	// protected by the one-time setup token below.
	defaultLinuxBindAddr   = "127.0.0.1:8080"
	defaultWindowsBindAddr = "127.0.0.1:8080"
	serverAuthSealPath     = "./vgt_workspace/security/server_auth.seal"
	serverSetupTokenPath   = "./vgt_workspace/security/server_setup_token"
)

// bindAddrIsLoopback reports whether an address is reachable only from this machine.
//
// Deliberately conservative: anything that is not a recognised loopback address counts
// as reachable, so an unusual bind string produces the louder notice rather than the
// quieter one. Understating exposure is the failure that matters here.
func bindAddrIsLoopback(bindAddr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(bindAddr))
	if err != nil {
		host = strings.TrimSpace(bindAddr)
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	parsed := net.ParseIP(host)
	return parsed != nil && parsed.IsLoopback()
}

type serverRuntimeOptions struct {
	ServerMode       bool
	BindAddr         string
	SetPasswordStdin bool
	SetPasswordValue string
	TLSCertPath      string
	TLSKeyPath       string
}

// ServerAuth coordinates authentication when Aethel runs in HTTP Server Mode.
var ServerAuth *security.ServerAuthManager

// serverSetupToken is the one-time secret that authorises the initial operator-password
// setup from a NON-loopback client. Without it, the first reachable HTTP client could claim
// the server (the VGT-100 FIND-001 takeover chain). It is generated per start, delivered only
// through the local console/file, and cleared once a password is configured.
var (
	serverSetupToken      string
	serverSetupTokenMutex sync.Mutex
	serverSetupTokenFile  = serverSetupTokenPath
)

// prepareServerSetupToken generates the one-time token for an exposed (non-loopback) server.
// Loopback-only servers do not need it: only the local operator can reach them. The token is
// written with 0600 under the workspace and printed to the server console once; if neither
// channel works the operator still has the environment override.
func prepareServerSetupToken(bindAddr string) {
	serverSetupTokenMutex.Lock()
	defer serverSetupTokenMutex.Unlock()
	serverSetupToken = ""
	if ServerAuth == nil || !ServerAuth.IsAuthRequired() || ServerAuth.IsConfigured() {
		_ = os.Remove(serverSetupTokenFile)
		return
	}
	if bindAddrIsLoopback(bindAddr) {
		_ = os.Remove(serverSetupTokenFile)
		return
	}
	if override := strings.TrimSpace(os.Getenv("AETHEL_SETUP_TOKEN")); override != "" {
		serverSetupToken = override
	} else {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			log.Printf("[SECURITY] Setup-Token konnte nicht erzeugt werden: %v", err)
			return
		}
		serverSetupToken = hex.EncodeToString(raw)
	}
	if err := writeSetupTokenFile(serverSetupTokenFile, serverSetupToken); err != nil {
		log.Printf("[SECURITY] Setup-Token-Datei konnte nicht geschrieben werden (%v); Token wird nur auf der Konsole ausgegeben.", err)
	}
	log.Printf("[SECURITY] Server-Modus ist NICHT nur an Loopback gebunden (%s). Der einmalige Setup-Token lautet: %s", bindAddr, serverSetupToken)
	log.Printf("[SECURITY] Setup-Token nur lokal an den Betreiber weitergeben; nach dem Setzen des Passworts wird er ungültig.")
}

func clearServerSetupToken() {
	serverSetupTokenMutex.Lock()
	defer serverSetupTokenMutex.Unlock()
	serverSetupToken = ""
	_ = os.Remove(serverSetupTokenFile)
}

func writeSetupTokenFile(path, token string) error {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	temp, err := os.CreateTemp(dir, ".setup_token_*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer func() { _ = os.Remove(tempName) }()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.WriteString(token + "\n"); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempName, path)
}

// requestIsLoopback reports whether the request came from this machine. RemoteAddr is the
// TCP peer address, not a header, so it cannot be spoofed by the client.
func requestIsLoopback(r *http.Request) bool {
	if r == nil {
		return false
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	host = strings.Trim(host, "[]")
	parsed := net.ParseIP(host)
	return parsed != nil && parsed.IsLoopback()
}

// setupTokenRequired reports whether the current request must present the one-time token.
func setupTokenRequired(r *http.Request) bool {
	if ServerAuth == nil || !ServerAuth.IsAuthRequired() || ServerAuth.IsConfigured() {
		return false
	}
	if requestIsLoopback(r) {
		return false
	}
	serverSetupTokenMutex.Lock()
	defer serverSetupTokenMutex.Unlock()
	return serverSetupToken != ""
}

// validateSetupToken compares a supplied token in constant time.
func validateSetupToken(supplied string) bool {
	serverSetupTokenMutex.Lock()
	defer serverSetupTokenMutex.Unlock()
	if serverSetupToken == "" || supplied == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(serverSetupToken), []byte(supplied)) == 1
}

func parseServerRuntimeOptions() serverRuntimeOptions {
	opts := serverRuntimeOptions{
		ServerMode:  runtime.GOOS != "windows",
		BindAddr:    defaultBindAddrForOS(),
		TLSCertPath: strings.TrimSpace(os.Getenv("AETHEL_TLS_CERT")),
		TLSKeyPath:  strings.TrimSpace(os.Getenv("AETHEL_TLS_KEY")),
	}

	envMode := strings.ToLower(strings.TrimSpace(os.Getenv("AETHEL_SERVER_MODE")))
	if envMode == "1" || envMode == "true" || envMode == "yes" || envMode == "server" {
		opts.ServerMode = true
	} else if (envMode == "0" || envMode == "false" || envMode == "desktop") && runtime.GOOS == "windows" {
		opts.ServerMode = false
	}

	if envAddr := strings.TrimSpace(os.Getenv("AETHEL_BIND_ADDR")); envAddr != "" {
		opts.BindAddr = envAddr
	}
	if envPort := strings.TrimSpace(os.Getenv("AETHEL_PORT")); envPort != "" {
		opts.BindAddr = applyPortToBindAddr(opts.BindAddr, envPort)
	}
	if initPw := strings.TrimSpace(os.Getenv("AETHEL_INIT_PASSWORD")); initPw != "" {
		opts.SetPasswordValue = initPw
	}

	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == "--server" || arg == "-server":
			opts.ServerMode = true
		case arg == "--desktop" && runtime.GOOS == "windows":
			opts.ServerMode = false
		case arg == "--set-password-stdin":
			opts.SetPasswordStdin = true
		case arg == "--set-password" && i+1 < len(args):
			i++
			opts.SetPasswordValue = args[i]
		case strings.HasPrefix(arg, "--set-password="):
			opts.SetPasswordValue = strings.TrimPrefix(arg, "--set-password=")
		case (arg == "--addr" || arg == "--bind") && i+1 < len(args):
			i++
			opts.BindAddr = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--addr="):
			opts.BindAddr = strings.TrimSpace(strings.TrimPrefix(arg, "--addr="))
		case strings.HasPrefix(arg, "--bind="):
			opts.BindAddr = strings.TrimSpace(strings.TrimPrefix(arg, "--bind="))
		case (arg == "--port" || arg == "-p") && i+1 < len(args):
			i++
			opts.BindAddr = applyPortToBindAddr(opts.BindAddr, strings.TrimSpace(args[i]))
		case strings.HasPrefix(arg, "--port="):
			opts.BindAddr = applyPortToBindAddr(opts.BindAddr, strings.TrimSpace(strings.TrimPrefix(arg, "--port=")))
		case arg == "--tls-cert" && i+1 < len(args):
			i++
			opts.TLSCertPath = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--tls-cert="):
			opts.TLSCertPath = strings.TrimSpace(strings.TrimPrefix(arg, "--tls-cert="))
		case arg == "--tls-key" && i+1 < len(args):
			i++
			opts.TLSKeyPath = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--tls-key="):
			opts.TLSKeyPath = strings.TrimSpace(strings.TrimPrefix(arg, "--tls-key="))
		}
	}

	return opts
}

func defaultBindAddrForOS() string {
	if runtime.GOOS == "windows" {
		return defaultWindowsBindAddr
	}
	return defaultLinuxBindAddr
}

func applyPortToBindAddr(addr, port string) string {
	port = strings.TrimPrefix(strings.TrimSpace(port), ":")
	if port == "" {
		return addr
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return "0.0.0.0:" + port
	}
	if host == "" {
		host = "0.0.0.0"
	}
	return net.JoinHostPort(host, port)
}

func handlePasswordProvisionCLI(opts serverRuntimeOptions) (bool, error) {
	if !opts.SetPasswordStdin && opts.SetPasswordValue == "" {
		return false, nil
	}

	var password string
	if opts.SetPasswordStdin {
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, 1024))
		if err != nil {
			return true, fmt.Errorf("failed to read password from stdin: %w", err)
		}
		password = strings.TrimRight(string(raw), "\r\n")
	} else {
		password = opts.SetPasswordValue
	}

	mgr, err := security.NewServerAuthManager(serverAuthSealPath, true)
	if err != nil {
		return true, fmt.Errorf("failed to initialize server auth store: %w", err)
	}
	if err := mgr.SetPassword(password); err != nil {
		return true, err
	}

	if opts.SetPasswordStdin {
		log.Println("✅ [SECURITY] Server-Operator-Passwort erfolgreich versiegelt (Argon2id + AES-256-GCM).")
		return true, nil
	}
	log.Println("✅ [SECURITY] Initiales Server-Operator-Passwort übernommen.")
	return false, nil
}

func initServerAuth(requireAuth bool) error {
	mgr, err := security.NewServerAuthManager(serverAuthSealPath, requireAuth)
	if err != nil {
		return err
	}
	ServerAuth = mgr
	return nil
}

func isPublicAuthPath(p string) bool {
	switch p {
	case "/health",
		"/v1/auth/status",
		"/v1/auth/login",
		"/v1/auth/logout",
		"/v1/auth/setup":
		return true
	default:
		return false
	}
}

func registerAuthRoutes(mux *http.ServeMux) {
	if mux == nil {
		return
	}
	mux.HandleFunc("/v1/auth/status", handleAuthStatus)
	mux.HandleFunc("/v1/auth/login", handleAuthLogin)
	mux.HandleFunc("/v1/auth/logout", handleAuthLogout)
	mux.HandleFunc("/v1/auth/setup", handleAuthSetup)
}

func handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	mode := "desktop"
	authRequired := false
	configured := true
	authenticated := true
	csrfToken := ""

	if ServerAuth != nil && ServerAuth.IsAuthRequired() {
		mode = "server"
		authRequired, configured, authenticated, csrfToken = ServerAuth.SessionStatus(r)
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"mode":                 mode,
		"os":                   runtime.GOOS,
		"auth_required":        authRequired,
		"configured":           configured,
		"authenticated":        authenticated,
		"csrf_token":           csrfToken,
		"setup_token_required": setupTokenRequired(r),
	})
}

func handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	if ServerAuth == nil || !ServerAuth.IsAuthRequired() {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":        "ok",
			"authenticated": true,
			"csrf_token":    "",
		})
		return
	}

	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": "Ungültige Anfrage."})
		return
	}

	sessionToken, csrfToken, err := ServerAuth.Authenticate(req.Password, r.RemoteAddr, r.UserAgent())
	if err != nil {
		if state != nil && state.audit != nil {
			_, _ = state.audit.Log("operator", "SERVER_AUTH_LOGIN", "server_gate", security.RiskHigh, "", "blocked", err.Error(), r.RemoteAddr)
		}
		switch {
		case errors.Is(err, security.ErrAuthRateLimited):
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"error": "Zu viele fehlgeschlagene Anmeldeversuche. Bitte 5 Minuten warten.",
			})
		case errors.Is(err, security.ErrAuthNotConfigured):
			w.WriteHeader(http.StatusPreconditionRequired)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"error":      "Kein Server-Passwort konfiguriert. Bitte Initial-Passwort festlegen.",
				"configured": false,
			})
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"error": "Ungültiges Operator-Passwort.",
			})
		}
		return
	}

	ServerAuth.WriteSessionCookie(w, r, sessionToken)
	if state != nil && state.audit != nil {
		_, _ = state.audit.Log("operator", "SERVER_AUTH_LOGIN", "server_gate", security.RiskLow, "", "allowed", "Operator authenticated", r.RemoteAddr)
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":        "ok",
		"authenticated": true,
		"csrf_token":    csrfToken,
	})
}
