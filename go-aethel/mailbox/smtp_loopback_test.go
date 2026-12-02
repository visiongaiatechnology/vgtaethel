package mailbox

// REAL Service.Send / buildMessage over SMTP loopback with test TLS.
//
// Production openSMTP (service_send.go) has exactly two transports:
//
//	SMTPSecurity "tls"      tls.DialWithDialer (implicit TLS)
//	SMTPSecurity "starttls" plaintext dial, STARTTLS mandatory, then StartTLS
//
// Both are driven end to end here against smtp_fake_test.go on 127.0.0.1 with a CA
// generated inside the test. The only production change is the documented
// smtpTLSConfig seam (the sibling of imapDialTLS): the test replaces it with the
// production tlsConfig plus the test CA root. ServerName verification, TLS 1.2
// minimum and InsecureSkipVerify=false stay exactly as production; the negative
// tests in smtp_negative_test.go prove that without the injected root the handshake
// is refused, so TLS verification was not weakened for testability.
//
// VERIFIED HERE (wire envelope and MIME message assertions in
// smtp_message_assert_test.go, failure paths in smtp_negative_test.go)
//
//  1. Envelope: EHLO, AUTH PLAIN, MAIL FROM:<configured address>, the exact RCPT
//     list in To-then-CC order, DATA and QUIT — asserted from the server's recorded
//     commands, not from Go's client return value.
//  2. Message: the DATA payload parses as a real MIME message with exactly the
//     production header set (From display name/address, To, Cc, Subject, Date,
//     generated Message-ID, MIME-Version, multipart/mixed) and the text body in a
//     quoted-printable text/plain part decodes to the submitted body.
//  3. Hard failures: wrong credentials is "SMTP authentication failed" with no MAIL
//     attempted; an unknown recipient is "SMTP recipient rejected" with no DATA; a
//     server that does not advertise STARTTLS is "SMTP server does not offer
//     STARTTLS"; an untrusted certificate is "secure SMTP connection failed" or
//     "SMTP STARTTLS negotiation failed" and no credential is sent.
//  4. Invalid outgoing messages are rejected before any socket is opened.
import (
	"crypto/tls"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go-aethel/security"
)

// installLoopbackSMTPTLS replaces the production smtpTLSConfig seam for the test
// and restores it in Cleanup. The replacement starts from the production
// configuration (so ServerName and MinVersion stay untouched) and only supplies the
// generated test CA as RootCAs; certificate verification stays enabled.
func installLoopbackSMTPTLS(t *testing.T, credentials *loopbackTLSCredentials) {
	t.Helper()
	original := smtpTLSConfig
	smtpTLSConfig = func(host string) *tls.Config {
		config := original(host)
		config.RootCAs = credentials.roots
		return config
	}
	t.Cleanup(func() { smtpTLSConfig = original })
}

// newLoopbackSMTPMailService builds the real mailbox.Service (real sealed config,
// real secret vault) pointed at the fake SMTP server's loopback port.
func newLoopbackSMTPMailService(t *testing.T, smtpPort int, mode, password string) *Service {
	t.Helper()
	directory := t.TempDir()
	vault, err := security.NewSecretVault(filepath.Join(directory, "vault.enc"), filepath.Join(directory, "vault.key"))
	if err != nil {
		t.Fatalf("mailbox: cannot create the test secret vault: %v", err)
	}
	service := NewService(filepath.Join(directory, "mail.enc"), vault)
	config := Config{
		Enabled: true, Email: "operator@example.com", DisplayName: "Operator", Username: loopbackIMAPUser,
		IMAPHost: "127.0.0.1", IMAPPort: 993,
		SMTPHost: "127.0.0.1", SMTPPort: smtpPort, SMTPSecurity: mode,
	}
	if err := service.SaveConfig(config, password); err != nil {
		t.Fatalf("mailbox: cannot save the loopback SMTP configuration: %v", err)
	}
	loaded, err := service.LoadConfig()
	if err != nil {
		t.Fatalf("mailbox: LoadConfig rejected the loopback SMTP configuration: %v", err)
	}
	if loaded.SMTPPort != smtpPort || loaded.SMTPSecurity != mode || loaded.SMTPHost != "127.0.0.1" {
		t.Fatalf("mailbox: LoadConfig round trip changed the SMTP target: %+v", loaded)
	}
	return service
}

// smtpBoundedError runs one Send with the test's time bound and closes the fake
// server on timeout, so a hung live path fails instead of stalling the suite.
func smtpBoundedError(t *testing.T, server *smtpLoopbackServer, label string, invoke func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- invoke() }()
	select {
	case err := <-done:
		return err
	case <-time.After(loopbackIMAPTimeout):
		server.Close()
		t.Fatalf("mailbox: %s did not return within %s against the loopback SMTP server", label, loopbackIMAPTimeout)
		return nil
	}
}

// smtpWaitFor waits for an asynchronous server-side observation, such as a failed
// TLS handshake the client already reported.
func smtpWaitFor(t *testing.T, description string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(loopbackIMAPTimeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("SMTP loopback: the fake server never observed %s within %s", description, loopbackIMAPTimeout)
}

func loopbackOutgoingMessage() OutgoingMessage {
	return OutgoingMessage{
		To:      []string{"ada.lindqvist@example.org", "tomas.weber@example.net"},
		CC:      []string{"cc@example.org"},
		Subject: "Loopback send test",
		Body:    "First line of the loopback body.\nSecond line with = sign and \u00fcmlaut.",
	}
}

// TestSMTPLoopbackSendImplicitTLS is the positive path for SMTPSecurity "tls".
func TestSMTPLoopbackSendImplicitTLS(t *testing.T) {
	credentials := loopbackTLSTestCredentials(t)
	installLoopbackSMTPTLS(t, credentials)
	server := startSMTPServer(t, smtpLoopbackImplicitTLS, credentials)
	service := newLoopbackSMTPMailService(t, server.port(t), "tls", loopbackIMAPPassword)
	outgoing := loopbackOutgoingMessage()

	if err := smtpBoundedError(t, server, "Send over implicit TLS", func() error { return service.Send(outgoing) }); err != nil {
		t.Fatalf("mailbox: Send over the implicit-TLS loopback SMTP server failed: %v", err)
	}
	if handshakes := server.handshakeCount(); handshakes != 1 {
		t.Fatalf("mailbox: the fake SMTP server completed %d TLS handshakes, want 1", handshakes)
	}
	auths := server.authAttempts()
	if len(auths) != 1 || !auths[0].accepted || auths[0].username != loopbackIMAPUser || auths[0].password != loopbackIMAPPassword {
		t.Fatalf("mailbox: SMTP AUTH evidence %+v, want one accepted PLAIN attempt with the configured credential", auths)
	}
	commands := server.commandLines()
	if len(commands) == 0 || commands[0] != "EHLO localhost" {
		t.Fatalf("mailbox: the SMTP session did not start with EHLO, commands=%v", commands)
	}
	if !strings.HasPrefix(commands[1], "AUTH PLAIN ") {
		t.Fatalf("mailbox: second SMTP command %q, want AUTH PLAIN over the established TLS connection", commands[1])
	}
	if slices.Contains(commands, "STARTTLS") {
		t.Fatalf("mailbox: implicit TLS mode sent a STARTTLS command: %v", commands)
	}
	assertLoopbackSMTPEnvelope(t, server, outgoing)
	assertLoopbackOutgoingMessage(t, server.envelopeSnapshot().data, outgoing)
	if failures := server.transportFailures(); len(failures) != 0 {
		t.Fatalf("mailbox: SMTP transport failures on the loopback server: %v", failures)
	}
}

// TestSMTPLoopbackSendSTARTTLS is the positive path for SMTPSecurity "starttls":
// the session starts in the clear, upgrades before AUTH and only then sends the
// message.
func TestSMTPLoopbackSendSTARTTLS(t *testing.T) {
	credentials := loopbackTLSTestCredentials(t)
	installLoopbackSMTPTLS(t, credentials)
	server := startSMTPServer(t, smtpLoopbackSTARTTLS, credentials)
	service := newLoopbackSMTPMailService(t, server.port(t), "starttls", loopbackIMAPPassword)
	outgoing := loopbackOutgoingMessage()

	if err := smtpBoundedError(t, server, "Send over STARTTLS", func() error { return service.Send(outgoing) }); err != nil {
		t.Fatalf("mailbox: Send over the STARTTLS loopback SMTP server failed: %v", err)
	}
	if upgrades := server.startTLSCount(); upgrades != 1 {
		t.Fatalf("mailbox: the fake SMTP server completed %d STARTTLS upgrades, want 1", upgrades)
	}
	if handshakes := server.handshakeCount(); handshakes != 1 {
		t.Fatalf("mailbox: the fake SMTP server completed %d TLS handshakes, want 1", handshakes)
	}
	commands := server.commandLines()
	wantOrder := []string{"EHLO localhost", "STARTTLS", "EHLO localhost"}
	if len(commands) < len(wantOrder) || !slices.Equal(commands[:len(wantOrder)], wantOrder) {
		t.Fatalf("mailbox: STARTTLS handshake order %v, want %v followed by AUTH", commands, wantOrder)
	}
	authIndex := slices.IndexFunc(commands, func(command string) bool { return strings.HasPrefix(command, "AUTH PLAIN ") })
	startTLSIndex := slices.Index(commands, "STARTTLS")
	if authIndex < 0 || authIndex < startTLSIndex {
		t.Fatalf("mailbox: AUTH at index %d, STARTTLS at index %d; the credential must only be sent after the upgrade", authIndex, startTLSIndex)
	}
	auths := server.authAttempts()
	if len(auths) != 1 || !auths[0].accepted {
		t.Fatalf("mailbox: SMTP AUTH evidence %+v, want one accepted PLAIN attempt after STARTTLS", auths)
	}
	assertLoopbackSMTPEnvelope(t, server, outgoing)
	assertLoopbackOutgoingMessage(t, server.envelopeSnapshot().data, outgoing)
	if failures := server.transportFailures(); len(failures) != 0 {
		t.Fatalf("mailbox: SMTP transport failures on the loopback server: %v", failures)
	}
}
