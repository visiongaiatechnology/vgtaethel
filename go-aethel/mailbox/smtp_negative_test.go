package mailbox

// SMTP loopback negative paths for smtp_loopback_test.go: rejected credentials,
// rejected recipients, a server without STARTTLS, an untrusted certificate and
// outgoing messages rejected before any socket is opened.
import (
	"crypto/tls"
	"slices"
	"strings"
	"testing"
)

// TestSMTPLoopbackWrongPassword keeps a rejected credential a hard error and proves
// the transaction never starts.
func TestSMTPLoopbackWrongPassword(t *testing.T) {
	credentials := loopbackTLSTestCredentials(t)
	installLoopbackSMTPTLS(t, credentials)
	server := startSMTPServer(t, smtpLoopbackImplicitTLS, credentials)
	service := newLoopbackSMTPMailService(t, server.port(t), "tls", "definitely-wrong-password")

	err := smtpBoundedError(t, server, "Send with a wrong SMTP password", func() error { return service.Send(loopbackOutgoingMessage()) })
	if err == nil || err.Error() != "SMTP authentication failed" {
		t.Fatalf("mailbox: Send with a wrong password returned %v, want %q", err, "SMTP authentication failed")
	}
	auths := server.authAttempts()
	if len(auths) != 1 || auths[0].accepted || auths[0].username != loopbackIMAPUser || auths[0].password != "definitely-wrong-password" {
		t.Fatalf("mailbox: SMTP AUTH evidence %+v, want one rejected attempt carrying the wrong test password", auths)
	}
	if envelopes := server.envelopeSnapshot(); envelopes.from != "" || len(envelopes.data) != 0 {
		t.Fatalf("mailbox: a rejected AUTH still started a mail transaction: %+v", envelopes)
	}
	for _, command := range server.commandLines() {
		if strings.HasPrefix(command, "MAIL FROM:") || strings.HasPrefix(command, "RCPT TO:") || command == "DATA" {
			t.Fatalf("mailbox: a rejected AUTH still sent %q", command)
		}
	}
	if transfers := server.transferCount(); transfers != 0 {
		t.Fatalf("mailbox: a rejected AUTH still completed %d transfers", transfers)
	}
}

// TestSMTPLoopbackRecipientRejected verifies unknown envelope recipients are hard
// failures and that no DATA is sent for a rejected transaction.
func TestSMTPLoopbackRecipientRejected(t *testing.T) {
	cases := []struct {
		name      string
		modify    func(*OutgoingMessage)
		wantRcpts []string
	}{
		{"To", func(message *OutgoingMessage) { message.To = []string{"ghost@example.org"} }, []string{"ghost@example.org"}},
		{"CC", func(message *OutgoingMessage) { message.CC = []string{"ghost2@example.org"} }, []string{"ghost2@example.org"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			credentials := loopbackTLSTestCredentials(t)
			installLoopbackSMTPTLS(t, credentials)
			server := startSMTPServer(t, smtpLoopbackImplicitTLS, credentials)
			service := newLoopbackSMTPMailService(t, server.port(t), "tls", loopbackIMAPPassword)
			outgoing := loopbackOutgoingMessage()
			testCase.modify(&outgoing)

			err := smtpBoundedError(t, server, "Send to a rejected recipient", func() error { return service.Send(outgoing) })
			if err == nil || err.Error() != "SMTP recipient rejected" {
				t.Fatalf("mailbox: Send to %v returned %v, want %q", testCase.wantRcpts, err, "SMTP recipient rejected")
			}
			envelopes := server.envelopeSnapshot()
			if !slices.Equal(envelopes.rejected, testCase.wantRcpts) {
				t.Fatalf("mailbox: the fake SMTP server recorded rejected recipients %v, want %v", envelopes.rejected, testCase.wantRcpts)
			}
			if len(envelopes.recipients) != 0 || len(envelopes.data) != 0 {
				t.Fatalf("mailbox: a rejected recipient still produced an accepted envelope: %+v", envelopes)
			}
			if transfers := server.transferCount(); transfers != 0 {
				t.Fatalf("mailbox: a rejected recipient still completed %d DATA transfers", transfers)
			}
			for _, command := range server.commandLines() {
				if command == "DATA" {
					t.Fatal("mailbox: DATA was sent although a recipient was rejected")
				}
			}
		})
	}
}

// TestSMTPLoopbackSTARTTLSNotOffered verifies the production "starttls" mode refuses
// a plaintext server that does not advertise STARTTLS.
func TestSMTPLoopbackSTARTTLSNotOffered(t *testing.T) {
	credentials := loopbackTLSTestCredentials(t)
	server := startSMTPServer(t, smtpLoopbackNoSTARTTLS, credentials)
	service := newLoopbackSMTPMailService(t, server.port(t), "starttls", loopbackIMAPPassword)

	err := smtpBoundedError(t, server, "Send to a server without STARTTLS", func() error { return service.Send(loopbackOutgoingMessage()) })
	if err == nil || err.Error() != "SMTP server does not offer STARTTLS" {
		t.Fatalf("mailbox: Send to a server without STARTTLS returned %v, want %q", err, "SMTP server does not offer STARTTLS")
	}
	if auths := server.authAttempts(); len(auths) != 0 {
		t.Fatalf("mailbox: credentials were sent to a server without STARTTLS: %+v", auths)
	}
	if transfers := server.transferCount(); transfers != 0 {
		t.Fatalf("mailbox: a message was sent in the clear to a server without STARTTLS")
	}
	commands := server.commandLines()
	if len(commands) != 1 || commands[0] != "EHLO localhost" {
		t.Fatalf("mailbox: expected only EHLO before the STARTTLS refusal, commands=%v", commands)
	}
}

// TestSMTPLoopbackTLSVerificationIsNotWeakened proves the production TLS
// verification still rejects the loopback certificate when the test CA is not
// injected: implicit TLS fails closed and STARTTLS never sends the credential.
func TestSMTPLoopbackTLSVerificationIsNotWeakened(t *testing.T) {
	// Deliberately no installLoopbackSMTPTLS: production smtpTLSConfig trusts only
	// the operating-system roots, so the test CA is unknown here.
	t.Run("implicit TLS", func(t *testing.T) {
		credentials := loopbackTLSTestCredentials(t)
		server := startSMTPServer(t, smtpLoopbackImplicitTLS, credentials)
		service := newLoopbackSMTPMailService(t, server.port(t), "tls", loopbackIMAPPassword)

		err := smtpBoundedError(t, server, "Send with an untrusted SMTP certificate", func() error { return service.Send(loopbackOutgoingMessage()) })
		if err == nil || err.Error() != "secure SMTP connection failed" {
			t.Fatalf("mailbox: Send with an untrusted server certificate returned %v, want %q", err, "secure SMTP connection failed")
		}
		smtpWaitFor(t, "the failed implicit TLS handshake", func() bool { return len(server.transportFailures()) > 0 })
		if auths := server.authAttempts(); len(auths) != 0 {
			t.Fatalf("mailbox: credentials reached an unverified server: %+v", auths)
		}
		if transfers := server.transferCount(); transfers != 0 {
			t.Fatalf("mailbox: a message was transferred over an unverified TLS connection")
		}
	})
	t.Run("STARTTLS", func(t *testing.T) {
		credentials := loopbackTLSTestCredentials(t)
		server := startSMTPServer(t, smtpLoopbackSTARTTLS, credentials)
		service := newLoopbackSMTPMailService(t, server.port(t), "starttls", loopbackIMAPPassword)

		err := smtpBoundedError(t, server, "Send with an untrusted STARTTLS certificate", func() error { return service.Send(loopbackOutgoingMessage()) })
		if err == nil || err.Error() != "SMTP STARTTLS negotiation failed" {
			t.Fatalf("mailbox: Send with an untrusted STARTTLS certificate returned %v, want %q", err, "SMTP STARTTLS negotiation failed")
		}
		smtpWaitFor(t, "the failed STARTTLS handshake", func() bool { return len(server.transportFailures()) > 0 })
		if upgrades := server.startTLSCount(); upgrades != 0 {
			t.Fatalf("mailbox: %d STARTTLS upgrades succeeded against an unverified certificate", upgrades)
		}
		if auths := server.authAttempts(); len(auths) != 0 {
			t.Fatalf("mailbox: credentials were sent after a failed STARTTLS handshake: %+v", auths)
		}
		if transfers := server.transferCount(); transfers != 0 {
			t.Fatalf("mailbox: a message was transferred after a failed STARTTLS handshake")
		}
	})
}

// TestSMTPLoopbackInvalidMessageNeverDials verifies production validation happens
// before openSMTP: no socket is opened for an unacceptable outgoing message.
func TestSMTPLoopbackInvalidMessageNeverDials(t *testing.T) {
	credentials := loopbackTLSTestCredentials(t)
	installLoopbackSMTPTLS(t, credentials)
	server := startSMTPServer(t, smtpLoopbackImplicitTLS, credentials)
	service := newLoopbackSMTPMailService(t, server.port(t), "tls", loopbackIMAPPassword)

	valid := loopbackOutgoingMessage()
	cases := []struct {
		name   string
		modify func(*OutgoingMessage)
		want   string
	}{
		{"empty recipients", func(message *OutgoingMessage) { message.To = nil }, "recipient list is invalid"},
		{"malformed recipient", func(message *OutgoingMessage) { message.To = []string{"not-an-address"} }, "recipient list is invalid"},
		{"malformed CC", func(message *OutgoingMessage) { message.CC = []string{"broken address"} }, "CC list is invalid"},
		{"subject header injection", func(message *OutgoingMessage) { message.Subject = "safe\r\nBcc: attacker@example.org" }, "mail subject contains a forbidden header break"},
		{"missing subject", func(message *OutgoingMessage) { message.Subject = "" }, "mail subject and body are required"},
		{"missing body", func(message *OutgoingMessage) { message.Body = "" }, "mail subject and body are required"},
	}
	for _, testCase := range cases {
		outgoing := valid
		testCase.modify(&outgoing)
		err := service.Send(outgoing)
		if err == nil || err.Error() != testCase.want {
			t.Fatalf("mailbox: Send with %s returned %v, want %q", testCase.name, err, testCase.want)
		}
	}
	if accepted := server.acceptedConnections(); accepted != 0 {
		t.Fatalf("mailbox: invalid outgoing messages opened %d SMTP connection(s); validation must reject them before dialing", accepted)
	}
	if commands := server.commandLines(); len(commands) != 0 {
		t.Fatalf("mailbox: invalid outgoing messages reached the SMTP server: %v", commands)
	}
}

// TestSMTPLoopbackProductionTLSConfigTrustsOnlySystemRoots pins the production SMTP
// TLS configuration behind the seam: system roots only, host name verification, TLS
// 1.2 minimum, never InsecureSkipVerify.
func TestSMTPLoopbackProductionTLSConfigTrustsOnlySystemRoots(t *testing.T) {
	config := smtpTLSConfig("smtp.example.com")
	if config == nil || config.ServerName != "smtp.example.com" || config.MinVersion != tls.VersionTLS12 || config.InsecureSkipVerify {
		t.Fatalf("mailbox: smtpTLSConfig = %+v, want ServerName smtp.example.com, TLS 1.2 minimum and verification enabled", config)
	}
	if config.RootCAs != nil {
		t.Fatal("mailbox: smtpTLSConfig supplies RootCAs; production must trust only the system roots")
	}
}
