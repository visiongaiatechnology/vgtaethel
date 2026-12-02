// STATUS: DIAMANT VGT SUPREME
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"go-aethel/security"
)

func handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	if ServerAuth == nil || !ServerAuth.IsAuthRequired() {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": "Server-Modus ist nicht aktiv."})
		return
	}
	if ServerAuth.IsConfigured() {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"error": "Server-Passwort ist bereits konfiguriert. Bitte regulär anmelden.",
		})
		return
	}

	var req struct {
		Password   string `json:"password"`
		SetupToken string `json:"setup_token"`
	}
	// The endpoint is public until a password exists, so the body is bounded before parsing.
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": "Ungültige Anfrage."})
		return
	}

	// A non-loopback first client must present the one-time token delivered through the
	// local console/file. This breaks the FIND-001 takeover chain: being first on the network
	// is no longer sufficient to claim the server.
	if setupTokenRequired(r) {
		supplied := strings.TrimSpace(req.SetupToken)
		if supplied == "" {
			supplied = strings.TrimSpace(r.Header.Get("X-Aethel-Setup-Token"))
		}
		if !validateSetupToken(supplied) {
			if state != nil && state.audit != nil {
				_, _ = state.audit.Log("remote-client", "SERVER_AUTH_SETUP", "server_gate", security.RiskHigh, "", "blocked", "Initial setup attempted without a valid one-time token", r.RemoteAddr)
			}
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"error":                "Setup-Token fehlt oder ist ungültig. Die Ersteinrichtung über das Netzwerk ist nur mit dem einmaligen Token möglich.",
				"setup_token_required": true,
			})
			return
		}
	}

	if err := ServerAuth.SetPassword(req.Password); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"error": "Passwort muss mindestens 10 Zeichen lang sein.",
		})
		return
	}

	sessionToken, csrfToken, err := ServerAuth.Authenticate(req.Password, r.RemoteAddr, r.UserAgent())
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": "Initiale Sitzung konnte nicht erstellt werden."})
		return
	}

	clearServerSetupToken()
	ServerAuth.WriteSessionCookie(w, r, sessionToken)
	if state != nil && state.audit != nil {
		_, _ = state.audit.Log("operator", "SERVER_AUTH_SETUP", "server_gate", security.RiskModerate, "", "allowed", "Initial server operator password sealed", r.RemoteAddr)
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":        "ok",
		"configured":    true,
		"authenticated": true,
		"csrf_token":    csrfToken,
	})
}

func handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	if ServerAuth != nil {
		ServerAuth.Logout(w, r)
	}
	if state != nil && state.audit != nil {
		_, _ = state.audit.Log("operator", "SERVER_AUTH_LOGOUT", "server_gate", security.RiskSafe, "", "allowed", "Operator logged out", r.RemoteAddr)
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":        "ok",
		"authenticated": false,
	})
}

func runHTTPServer(app *App, sub fs.FS, opts serverRuntimeOptions) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if ServerAuth == nil {
		if err := initServerAuth(true); err != nil {
			return fmt.Errorf("failed to initialize server auth: %w", err)
		}
	}
	// An exposed (non-loopback) server that has no operator password must not be claimable by
	// the first reachable client. The one-time token is generated before the listener starts.
	prepareServerSetupToken(opts.BindAddr)

	app.startup(ctx)
	app.domReady(ctx)
	defer app.shutdown(ctx)

	if !ServerAuth.IsConfigured() {
		// The notice is proportionate to the actual exposure rather than unconditional.
		// A server bound to loopback is reachable only from this machine, so a warning
		// marker overstates it; a server bound to a routable address is reachable by
		// anyone who can route to it, and that deserves the marker. The information is
		// never withheld — only its severity is stated honestly.
		if bindAddrIsLoopback(opts.BindAddr) {
			log.Printf("[SECURITY] Kein Server-Passwort konfiguriert. Der Server ist nur lokal erreichbar (%s).", opts.BindAddr)
		} else {
			log.Printf("[SECURITY] WARNUNG: Kein Server-Passwort konfiguriert und der Server ist von aussen erreichbar (%s)! Passwort per --set-password-stdin festlegen.", opts.BindAddr)
		}
	} else {
		log.Printf("[SECURITY] Login-Schutz aktiv (Argon2id + AES-256-GCM Session Gate) auf %s.", opts.BindAddr)
	}

	staticFileServer := http.FileServer(http.FS(sub))

	rootHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isAPIPath(r.URL.Path) || r.URL.Path == "/assets/earth_day.jpg" {
			APIHandler.ServeHTTP(w, r)
			return
		}
		sw := secureResponseWriter{ResponseWriter: w}
		// Every embedded asset, not only the HTML.
		//
		// These files are baked into the binary with go:embed, so a copy the browser holds
		// can only ever be a copy of a previous build — the running process cannot have a
		// newer one. Serving them with no Cache-Control at all left the browser to apply
		// heuristic freshness, and it then reused modules it had fetched earlier. That is
		// why the module tags in index.html carry cache-busters, and it is why a change to a
		// module reached only through an import could fail to arrive on a plain refresh:
		// ui.js imports sphere/index.js without a query string, and that imports apps/*.js
		// the same way, so none of the three could be invalidated from index.html.
		//
		// Setting it here covers every asset at once. Adding a version query to each import
		// statement would be the same fact written in forty places.
		sw.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		staticFileServer.ServeHTTP(sw, r)
	})

	srv := &http.Server{
		Addr:              opts.BindAddr,
		Handler:           rootHandler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	errCh := make(chan error, 1)
	go security.ProtectBackgroundTask("server.listener", func() {
		if opts.TLSCertPath != "" && opts.TLSKeyPath != "" {
			srv.TLSConfig = &tls.Config{
				MinVersion: tls.VersionTLS12,
			}
			log.Printf("🌐 [SERVER] VGT AETHEL läuft im HTTPS Server-Modus auf https://%s", opts.BindAddr)
			if err := srv.ListenAndServeTLS(opts.TLSCertPath, opts.TLSKeyPath); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
			return
		}
		log.Printf("🌐 [SERVER] VGT AETHEL läuft im HTTP Server-Modus auf http://%s", opts.BindAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	})

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		log.Printf("🔴 [SERVER] Signal %v empfangen — fahre AETHEL Server kontrolliert herunter...", sig)
	case err := <-errCh:
		return err
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer shutdownCancel()
	return srv.Shutdown(shutdownCtx)
}
