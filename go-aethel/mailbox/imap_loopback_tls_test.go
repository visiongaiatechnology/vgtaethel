package mailbox

// POSITIVE Service end-to-end path over real TLS loopback.
//
// Production dials IMAP through the seam `imapDialTLS` (mailbox/service_sync.go),
// whose default is the verified imapclient.DialWithDialerTLS. This file replaces
// that seam for the duration of a test only: the replacement performs a real
// tls.DialWithDialer with RootCAs containing a CA generated inside the test, so
// certificate verification stays enabled and nothing is installed into the host
// trust store. The fake IMAP4rev1 server from imap_loopback_helper_test.go answers
// over a tls.Listener front end.
//
// These tests drive the real mailbox.Service (real SaveConfig/LoadConfig/NewService,
// real secret vault, real archive store) and assert the positive path end to end:
// TestConnection, ListFolders, ListMessages with subject/sender/date/preview/unread/
// message-id/ordering, the encrypted archive upsert, and a hard authentication error
// for a wrong password. The production TLS config itself is unchanged and remains
// pinned by TestIMAPLoopbackProductionTLSConfigTrustsOnlySystemRoots.
import (
	"crypto/ecdsa"
	"crypto/elliptic"
	cryptorand "crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	imapclient "github.com/emersion/go-imap/client"
	"go-aethel/security"
)

// loopbackTLSCredentials is a test-generated CA plus a 127.0.0.1/localhost leaf.
// The private keys never leave this process and the CA is never installed into an
// operating system trust store; only the injected dialer receives the root.
type loopbackTLSCredentials struct {
	server *tls.Config
	roots  *x509.CertPool
}

func loopbackTLSTestCredentials(t *testing.T) *loopbackTLSCredentials {
	t.Helper()
	notBefore, notAfter := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), cryptorand.Reader)
	if err != nil {
		t.Fatalf("loopback TLS: cannot generate the test CA key: %v", err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "VGT loopback test CA"},
		NotBefore: notBefore, NotAfter: notAfter, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(cryptorand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("loopback TLS: cannot create the test CA: %v", err)
	}
	caCertificate, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("loopback TLS: cannot parse the test CA: %v", err)
	}
	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), cryptorand.Reader)
	if err != nil {
		t.Fatalf("loopback TLS: cannot generate the server key: %v", err)
	}
	serverTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: notBefore, NotAfter: notAfter,
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:    []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	serverDER, err := x509.CreateCertificate(cryptorand.Reader, serverTemplate, caCertificate, &serverKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("loopback TLS: cannot create the server certificate: %v", err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(caCertificate)
	return &loopbackTLSCredentials{
		server: &tls.Config{
			Certificates: []tls.Certificate{{Certificate: [][]byte{serverDER}, PrivateKey: serverKey}},
			MinVersion:   tls.VersionTLS12,
		},
		roots: roots,
	}
}

// installLoopbackIMAPDial replaces the production imapDialTLS seam for the test and
// restores the original function in Cleanup. Verification stays enabled: the only
// change is the test CA root and a real tls.DialWithDialer handshake.
func installLoopbackIMAPDial(t *testing.T, credentials *loopbackTLSCredentials) {
	t.Helper()
	original := imapDialTLS
	imapDialTLS = func(dialer *net.Dialer, address string, config *tls.Config) (*imapclient.Client, error) {
		secured := config.Clone()
		secured.RootCAs = credentials.roots
		connection, err := tls.DialWithDialer(dialer, "tcp", address, secured)
		if err != nil {
			return nil, err
		}
		client, err := imapclient.New(connection)
		if err != nil {
			_ = connection.Close()
			return nil, err
		}
		return client, nil
	}
	t.Cleanup(func() { imapDialTLS = original })
}

// loopbackTLSProxy terminates TLS on the loopback interface and forwards the
// decrypted stream to the plaintext fake IMAP server. It is the tls.Listener front
// end the production Service connects to.
type loopbackTLSProxy struct {
	listener    net.Listener
	target      string
	mu          sync.Mutex
	connections map[net.Conn]struct{}
	handshakes  int
	failures    []string
	closed      bool
	wg          sync.WaitGroup
	closeOnce   sync.Once
}

func startLoopbackTLSProxy(t *testing.T, target string, config *tls.Config) *loopbackTLSProxy {
	t.Helper()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", config)
	if err != nil {
		t.Fatalf("loopback TLS proxy: cannot listen on 127.0.0.1: %v", err)
	}
	proxy := &loopbackTLSProxy{listener: listener, target: target, connections: map[net.Conn]struct{}{}}
	proxy.wg.Add(1)
	go proxy.acceptLoop()
	t.Cleanup(proxy.Close)
	return proxy
}

func (p *loopbackTLSProxy) address() string { return p.listener.Addr().String() }

func (p *loopbackTLSProxy) port(t *testing.T) int {
	t.Helper()
	_, portText, err := net.SplitHostPort(p.address())
	if err != nil {
		t.Fatalf("loopback TLS proxy: cannot read its port from %q: %v", p.address(), err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("loopback TLS proxy: port %q is not a number: %v", portText, err)
	}
	return port
}

// Close closes the listener and every accepted connection, then joins all proxy
// goroutines so a failed test cannot leave one behind.
func (p *loopbackTLSProxy) Close() {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		connections := make([]net.Conn, 0, len(p.connections))
		for connection := range p.connections {
			connections = append(connections, connection)
		}
		p.mu.Unlock()
		_ = p.listener.Close()
		for _, connection := range connections {
			_ = connection.Close()
		}
		p.wg.Wait()
	})
}

func (p *loopbackTLSProxy) acceptLoop() {
	defer p.wg.Done()
	for {
		connection, err := p.listener.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			_ = connection.Close()
			return
		}
		p.connections[connection] = struct{}{}
		p.wg.Add(1)
		p.mu.Unlock()
		go func() {
			defer p.wg.Done()
			defer p.forgetConnection(connection)
			p.serve(connection)
		}()
	}
}

func (p *loopbackTLSProxy) forgetConnection(connection net.Conn) {
	p.mu.Lock()
	delete(p.connections, connection)
	p.mu.Unlock()
	_ = connection.Close()
}

func (p *loopbackTLSProxy) serve(raw net.Conn) {
	secured, ok := raw.(*tls.Conn)
	if !ok {
		p.recordFailure("accepted connection is not a TLS connection")
		return
	}
	_ = secured.SetDeadline(time.Now().Add(loopbackIMAPTimeout))
	if err := secured.Handshake(); err != nil {
		p.recordFailure(err.Error())
		return
	}
	_ = secured.SetDeadline(time.Time{})
	p.mu.Lock()
	p.handshakes++
	p.mu.Unlock()
	upstream, err := net.DialTimeout("tcp", p.target, loopbackIMAPTimeout)
	if err != nil {
		p.recordFailure("cannot reach the fake IMAP server: " + err.Error())
		return
	}
	defer func() { _ = upstream.Close() }()
	copied := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(upstream, secured); copied <- struct{}{} }()
	go func() { _, _ = io.Copy(secured, upstream); copied <- struct{}{} }()
	<-copied
	_ = secured.Close()
	_ = upstream.Close()
	<-copied
}

func (p *loopbackTLSProxy) recordFailure(reason string) {
	p.mu.Lock()
	p.failures = append(p.failures, reason)
	p.mu.Unlock()
}

func (p *loopbackTLSProxy) handshakeCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.handshakes
}

func (p *loopbackTLSProxy) handshakeFailures() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.failures...)
}

// newLoopbackTLSMailService builds the real mailbox.Service pointed at the TLS
// listener, using the real vault and sealed config in a temporary directory.
func newLoopbackTLSMailService(t *testing.T, port int, password string) *Service {
	t.Helper()
	directory := t.TempDir()
	vault, err := security.NewSecretVault(filepath.Join(directory, "vault.enc"), filepath.Join(directory, "vault.key"))
	if err != nil {
		t.Fatalf("mailbox: cannot create the test secret vault: %v", err)
	}
	service := NewService(filepath.Join(directory, "mail.enc"), vault)
	config := Config{
		Enabled: true, Email: "operator@example.com", DisplayName: "Operator", Username: loopbackIMAPUser,
		IMAPHost: "127.0.0.1", IMAPPort: port, SMTPHost: "127.0.0.1", SMTPPort: 587, SMTPSecurity: "tls",
	}
	if err := service.SaveConfig(config, password); err != nil {
		t.Fatalf("mailbox: cannot save the loopback TLS mail configuration: %v", err)
	}
	loaded, err := service.LoadConfig()
	if err != nil {
		t.Fatalf("mailbox: LoadConfig rejected the loopback TLS configuration: %v", err)
	}
	if loaded.IMAPPort != port || loaded.IMAPHost != "127.0.0.1" || loaded.Username != loopbackIMAPUser {
		t.Fatalf("mailbox: LoadConfig round trip changed the IMAP target: %+v", loaded)
	}
	return service
}

// loopbackTLSService stands up the fake IMAP server, the TLS front end and a real
// Service wired to it through the injected production dial seam.
func loopbackTLSService(t *testing.T, password string) (*loopbackIMAPServer, *loopbackTLSProxy, *Service) {
	t.Helper()
	server := startLoopbackIMAP(t)
	credentials := loopbackTLSTestCredentials(t)
	proxy := startLoopbackTLSProxy(t, server.address(), credentials.server)
	installLoopbackIMAPDial(t, credentials)
	service := newLoopbackTLSMailService(t, proxy.port(t), password)
	return server, proxy, service
}

// loopbackBoundedError runs one Service call with the test's time bound and closes
// the fake server on timeout, so a hung live path fails instead of stalling.
func loopbackBoundedError(t *testing.T, server *loopbackIMAPServer, label string, invoke func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- invoke() }()
	select {
	case err := <-done:
		return err
	case <-time.After(loopbackIMAPTimeout):
		server.Close()
		t.Fatalf("mailbox: %s did not return within %s against the loopback TLS IMAP server", label, loopbackIMAPTimeout)
		return nil
	}
}

// TestIMAPLoopbackServicePositivePath verifies the positive live-IMAP path through
// the real Service over a verified TLS loopback connection.
func TestIMAPLoopbackServicePositivePath(t *testing.T) {
	server, proxy, service := loopbackTLSService(t, loopbackIMAPPassword)

	if err := loopbackBoundedError(t, server, "TestConnection", service.TestConnection); err != nil {
		t.Fatalf("mailbox: TestConnection against the loopback TLS IMAP server failed: %v", err)
	}

	// Production sorts folder names case-insensitively.
	folders, err := service.ListFolders()
	if err != nil {
		t.Fatalf("mailbox: ListFolders failed against the loopback TLS IMAP server: %v", err)
	}
	wantFolders := []string{"Archive", "INBOX", "Sent", "Trash"}
	if len(folders) != len(wantFolders) {
		t.Fatalf("mailbox: ListFolders returned %d folders, want %d: %+v", len(folders), len(wantFolders), folders)
	}
	for index, want := range wantFolders {
		if folders[index].Name != want || folders[index].Delimiter != loopbackIMAPDelimiter {
			t.Fatalf("mailbox: ListFolders[%d] = {%q delimiter %q}, want {%q delimiter %q}",
				index, folders[index].Name, folders[index].Delimiter, want, loopbackIMAPDelimiter)
		}
	}

	messages, err := service.ListMessages(10)
	if err != nil {
		t.Fatalf("mailbox: ListMessages failed against the loopback TLS IMAP server: %v", err)
	}
	expected := loopbackInbox()
	if len(messages) != len(expected) {
		t.Fatalf("mailbox: ListMessages returned %d messages, want %d", len(messages), len(expected))
	}
	for index, message := range messages {
		mail := expected[index]
		if message.UID != mail.uid || message.Folder != "INBOX" {
			t.Fatalf("mailbox: message %d is UID %d in folder %q, want UID %d in INBOX", index, message.UID, message.Folder, mail.uid)
		}
		if message.Subject != mail.subject {
			t.Fatalf("mailbox: message %d subject %q, want %q", index, message.Subject, mail.subject)
		}
		wantFrom := mail.fromName + " <" + mail.fromAddress + ">"
		if message.From != wantFrom {
			t.Fatalf("mailbox: message %d from %q, want %q", index, message.From, wantFrom)
		}
		if !message.Date.Equal(mail.envelopeDate) {
			t.Fatalf("mailbox: message %d date %s, want %s", index, message.Date.UTC(), mail.envelopeDate)
		}
		if message.Preview != mail.preview {
			t.Fatalf("mailbox: message %d preview %q, want %q", index, message.Preview, mail.preview)
		}
		if wantUnread := !containsFlag(mail.flags, "\\Seen"); message.Unread != wantUnread {
			t.Fatalf("mailbox: message %d unread=%v, want %v", index, message.Unread, wantUnread)
		}
		if message.MessageID != mail.messageID || message.InReplyTo != mail.inReplyTo {
			t.Fatalf("mailbox: message %d message-id/in-reply-to %q/%q, want %q/%q",
				index, message.MessageID, message.InReplyTo, mail.messageID, mail.inReplyTo)
		}
		if message.SpamClass == "" || message.SpamScore < 0 {
			t.Fatalf("mailbox: message %d has no spam assessment: score=%d class=%q", index, message.SpamScore, message.SpamClass)
		}
	}
	// Production sorts newest first.
	if !messages[0].Date.After(messages[1].Date) {
		t.Fatalf("mailbox: messages are not newest-first: %s then %s", messages[0].Date.UTC(), messages[1].Date.UTC())
	}

	// The real ML-DSA-signed archive must hold both fetched messages.
	for _, mail := range expected {
		stored, ok := service.store.Message("INBOX", mail.uid)
		if !ok {
			t.Fatalf("mailbox: the archive has no INBOX message with UID %d after ListMessages", mail.uid)
		}
		if stored.AccountID != "operator@example.com" || stored.Folder != "INBOX" {
			t.Fatalf("mailbox: archived message %d has account/folder %q/%q", mail.uid, stored.AccountID, stored.Folder)
		}
		if stored.Subject != mail.subject || stored.TextBody != mail.preview {
			t.Fatalf("mailbox: archived message %d subject/body %q/%q, want %q/%q",
				mail.uid, stored.Subject, stored.TextBody, mail.subject, mail.preview)
		}
		if stored.SpamClass == "" || stored.SyncedAt.IsZero() {
			t.Fatalf("mailbox: archived message %d is missing spam assessment or sync time", mail.uid)
		}
	}

	if handshakes := proxy.handshakeCount(); handshakes < 3 {
		t.Fatalf("mailbox: only %d TLS handshakes reached the loopback TLS listener; TestConnection, ListFolders and ListMessages must each connect over TLS", handshakes)
	}
	if failures := proxy.handshakeFailures(); len(failures) != 0 {
		t.Fatalf("mailbox: TLS handshake failures on the loopback listener: %v", failures)
	}
	commands := server.commands()
	for _, command := range []string{"LOGIN", "EXAMINE", "FETCH"} {
		if loopbackCommandCount(commands, command) == 0 {
			t.Fatalf("mailbox: the fake IMAP server saw no %s command; observed=%v", command, commands)
		}
	}
}

// TestIMAPLoopbackServiceWrongPassword keeps a wrong credential a hard error on the
// positive TLS path: no silent success, and the server sees the rejected LOGIN.
func TestIMAPLoopbackServiceWrongPassword(t *testing.T) {
	server, _, service := loopbackTLSService(t, "wrong-password")

	for _, call := range []struct {
		name   string
		invoke func() error
	}{
		{"TestConnection", service.TestConnection},
		{"ListMessages", func() error { _, err := service.ListMessages(5); return err }},
		{"ListFolders", func() error { _, err := service.ListFolders(); return err }},
	} {
		err := loopbackBoundedError(t, server, call.name, call.invoke)
		if err == nil {
			t.Fatalf("mailbox: %s succeeded with a wrong password; an unauthenticated mailbox must not open", call.name)
		}
		if err.Error() != "IMAP authentication failed" {
			t.Fatalf("mailbox: %s with a wrong password returned %q, want %q", call.name, err.Error(), "IMAP authentication failed")
		}
	}
	attempts := server.loginAttempts()
	if len(attempts) == 0 {
		t.Fatal("mailbox: the fake IMAP server never saw a LOGIN attempt for the wrong-password calls")
	}
	for index, attempt := range attempts {
		if attempt.accepted || attempt.password != "wrong-password" {
			t.Fatalf("mailbox: login attempt %d = %+v, want a rejected attempt with the wrong test password", index, attempt)
		}
	}
}
