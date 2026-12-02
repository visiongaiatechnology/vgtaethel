package mailbox

// Integration test over real loopback TCP: imap_loopback_helper_test.go starts a
// minimal IMAP4rev1 fake on 127.0.0.1 (ephemeral port), and these tests drive a real
// network stack through it.
//
// VERIFIED HERE
//
//  1. The fake server is strict: unknown commands, commands in the wrong IMAP state,
//     unsupported FETCH items and a wrong password get tagged BAD/NO, never OK
//     (TestIMAPLoopbackServerStrictness).
//  2. The real github.com/emersion/go-imap v1.2.1 client — the library
//     service_sync.go uses — parses realistic messages over TCP: ENVELOPE
//     subject/sender/date/message-id/in-reply-to, UID, FLAGS, INTERNALDATE,
//     RFC822.SIZE, BODYSTRUCTURE and the BODY.PEEK[] literal with the partial marker
//     BODY.PEEK[]<0.131072> that ListFolderMessages requests. The fetched body goes
//     through the production extractPreview()/boundedText() helpers and the
//     production containsFlag() derives the unread state; a wrong password surfaces
//     as an authentication error (TestIMAPLoopbackServerProtocol).
//  3. The real mailbox.Service (real SaveConfig/LoadConfig/NewService and real secret
//     vault) refuses the plaintext listener and never sends the credential: the fake
//     observes the client's TLS ClientHello, zero IMAP commands and zero LOGIN
//     attempts (TestIMAPLoopbackServiceFailsClosed).
//
//  4. The positive Service path itself — TestConnection/ListFolders/ListMessages
//     succeeding, the archive upsert and a hard wrong-password error — is driven over
//     verified TLS in imap_loopback_tls_test.go through the production imapDialTLS
//     seam (test-generated CA root, verification enabled). Production keeps system
//     roots only, pinned by TestIMAPLoopbackProductionTLSConfigTrustsOnlySystemRoots.
import (
	"bufio"
	"crypto/tls"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap"
	imapclient "github.com/emersion/go-imap/client"
	"go-aethel/security"
)

// TestIMAPLoopbackServerProtocol drives the real go-imap client over real TCP and
// verifies that the fake server's wire format yields the messages, envelope fields,
// flags and body previews ListFolderMessages expects.
func TestIMAPLoopbackServerProtocol(t *testing.T) {
	server := startLoopbackIMAP(t)
	expected := loopbackInbox()
	dialer := &net.Dialer{Timeout: loopbackIMAPTimeout}

	client, err := imapclient.DialWithDialer(dialer, server.address())
	if err != nil {
		t.Fatalf("loopback IMAP: the real go-imap client could not read the fake greeting over TCP: %v", err)
	}
	defer func() { _ = client.Logout() }()
	if client.IsTLS() {
		t.Fatal("loopback IMAP: the plaintext client reported TLS; the protocol test would not exercise plain IMAP")
	}

	capabilities, err := client.Capability()
	if err != nil {
		t.Fatalf("loopback IMAP: CAPABILITY failed: %v", err)
	}
	for _, capability := range []string{"IMAP4rev1", "IDLE"} {
		if !capabilities[capability] {
			t.Fatalf("loopback IMAP: the fake server did not advertise %q; capabilities=%v", capability, capabilities)
		}
	}

	// A wrong password must be a tagged NO that the real client surfaces as an
	// error. A silent success here would hide credential failures.
	wrongClient, err := imapclient.DialWithDialer(dialer, server.address())
	if err != nil {
		t.Fatalf("loopback IMAP: second client could not read the fake greeting: %v", err)
	}
	wrongErr := wrongClient.Login(loopbackIMAPUser, "wrong-password")
	if wrongErr == nil {
		t.Fatal("loopback IMAP: the fake server accepted a wrong password; authentication failures would be silent")
	}
	if !strings.Contains(wrongErr.Error(), "authentication failed") {
		t.Fatalf("loopback IMAP: wrong password produced %q, want an authentication failure", wrongErr.Error())
	}
	loopbackWaitFor(t, "the rejected LOGIN", func() bool { return len(server.loginAttempts()) >= 1 })
	rejected := server.loginAttempts()[0]
	if rejected.accepted || rejected.username != loopbackIMAPUser || rejected.password != "wrong-password" {
		t.Fatalf("loopback IMAP: the fake server recorded %+v for the rejected LOGIN; the strictness assertion would be meaningless", rejected)
	}
	if err := wrongClient.Logout(); err != nil {
		t.Fatalf("loopback IMAP: LOGOUT after a rejected LOGIN failed: %v", err)
	}

	if err := client.Login(loopbackIMAPUser, loopbackIMAPPassword); err != nil {
		t.Fatalf("loopback IMAP: the fake server rejected the test credential: %v", err)
	}

	delimiters := make(map[string]string, len(loopbackFolders))
	for _, folder := range loopbackListFolders(t, client) {
		if folder != nil {
			delimiters[folder.Name] = folder.Delimiter
		}
	}
	for _, name := range loopbackFolders {
		if delimiter, ok := delimiters[name]; !ok || delimiter != loopbackIMAPDelimiter {
			t.Fatalf("loopback IMAP: LIST folder %q delimiter %q (present=%v), want %q; got %v", name, delimiter, ok, loopbackIMAPDelimiter, delimiters)
		}
	}

	// service_sync.go calls Select(folder, true), which go-imap sends as EXAMINE.
	selected, err := client.Select("INBOX", true)
	if err != nil {
		t.Fatalf("loopback IMAP: EXAMINE INBOX failed: %v", err)
	}
	if selected.Messages != uint32(len(expected)) || !selected.ReadOnly {
		t.Fatalf("loopback IMAP: EXAMINE reported %d messages read-only=%v, want %d read-only=true", selected.Messages, selected.ReadOnly, len(expected))
	}

	// Exactly the fetch items and partial section ListFolderMessages builds.
	section := &imap.BodySectionName{Peek: true, Partial: []int{0, 128 << 10}}
	sequence := new(imap.SeqSet)
	sequence.AddRange(1, uint32(len(expected)))
	messages := loopbackFetchMessages(t, client, sequence, []imap.FetchItem{
		imap.FetchEnvelope, imap.FetchFlags, imap.FetchUid, section.FetchItem(),
	})
	if len(messages) != len(expected) {
		t.Fatalf("loopback IMAP: FETCH returned %d messages, want %d", len(messages), len(expected))
	}
	for index, message := range messages {
		mail := expected[index]
		if message.SeqNum != mail.seqNum || message.Uid != mail.uid {
			t.Fatalf("loopback IMAP: message %d is sequence %d/UID %d, want %d/%d", index, message.SeqNum, message.Uid, mail.seqNum, mail.uid)
		}
		if unread := !containsFlag(message.Flags, imap.SeenFlag); unread != !containsFlag(mail.flags, imap.SeenFlag) {
			t.Fatalf("loopback IMAP: message %d unread=%v, want %v (flags=%v)", index, unread, !containsFlag(mail.flags, imap.SeenFlag), message.Flags)
		}
		envelope := message.Envelope
		if envelope == nil || len(envelope.From) != 1 {
			t.Fatalf("loopback IMAP: message %d has envelope %+v, want one sender", index, envelope)
		}
		if envelope.Subject != mail.subject || !envelope.Date.UTC().Equal(mail.envelopeDate) {
			t.Fatalf("loopback IMAP: message %d subject/date %q/%s, want %q/%s", index, envelope.Subject, envelope.Date.UTC(), mail.subject, mail.envelopeDate)
		}
		if envelope.From[0].PersonalName != mail.fromName || envelope.From[0].Address() != mail.fromAddress {
			t.Fatalf("loopback IMAP: message %d sender %q <%s>, want %q <%s>", index, envelope.From[0].PersonalName, envelope.From[0].Address(), mail.fromName, mail.fromAddress)
		}
		if envelope.MessageId != mail.messageID || envelope.InReplyTo != mail.inReplyTo {
			t.Fatalf("loopback IMAP: message %d message-id/in-reply-to %q/%q, want %q/%q", index, envelope.MessageId, envelope.InReplyTo, mail.messageID, mail.inReplyTo)
		}
		body := message.GetBody(section)
		if body == nil {
			t.Fatalf("loopback IMAP: message %d: BODY.PEEK[] was requested but no BODY[] section matched; "+
				"ListFolderMessages calls GetBody(section) with the partial section and would silently produce an empty preview", mail.seqNum)
		}
		if preview := extractPreview(body); preview != mail.preview {
			t.Fatalf("loopback IMAP: message %d preview %q, want %q", index, preview, mail.preview)
		}
	}
	if !expected[0].envelopeDate.After(expected[1].envelopeDate) {
		t.Fatal("loopback IMAP: fixture error: the first message must be newer than the second")
	}

	metadata := loopbackFetchMessages(t, client, sequence, []imap.FetchItem{imap.FetchInternalDate, imap.FetchBodyStructure, imap.FetchRFC822Size})
	if len(metadata) != len(expected) {
		t.Fatalf("loopback IMAP: metadata FETCH returned %d messages, want %d", len(metadata), len(expected))
	}
	for index, message := range metadata {
		mail := expected[index]
		if message.InternalDate.IsZero() || !message.InternalDate.UTC().Equal(mail.internalDate) {
			t.Fatalf("loopback IMAP: message %d INTERNALDATE %s, want %s", index, message.InternalDate, mail.internalDate)
		}
		if message.Size != uint32(len(mail.messageBytes)) {
			t.Fatalf("loopback IMAP: message %d RFC822.SIZE %d, want %d", index, message.Size, len(mail.messageBytes))
		}
		structure := message.BodyStructure
		if structure == nil || structure.MIMEType != "text" || structure.MIMESubType != "plain" {
			t.Fatalf("loopback IMAP: message %d BODYSTRUCTURE %+v, want text/plain", index, structure)
		}
		if structure.Lines != mail.lines || structure.Size != uint32(len(mail.bodyText)) {
			t.Fatalf("loopback IMAP: message %d body lines/octets %d/%d, want %d/%d", index, structure.Lines, structure.Size, mail.lines, len(mail.bodyText))
		}
	}

	if err := client.Noop(); err != nil {
		t.Fatalf("loopback IMAP: NOOP failed: %v", err)
	}
	if err := client.Logout(); err != nil {
		t.Fatalf("loopback IMAP: LOGOUT failed: %v", err)
	}
	commands := server.commands()
	for name, want := range map[string]int{"CAPABILITY": 1, "LOGIN": 2, "LIST": 1, "EXAMINE": 1, "FETCH": 2, "NOOP": 1, "LOGOUT": 2, "SELECT": 0} {
		if got := loopbackCommandCount(commands, name); got != want {
			t.Fatalf("loopback IMAP: the fake server saw %d %s commands, want %d; observed=%v", got, name, want, commands)
		}
	}
	if server.sawPlaintextTLSHello() {
		t.Fatal("loopback IMAP: the plaintext protocol client sent a TLS ClientHello; the tests are not separated")
	}
}

// TestIMAPLoopbackServerStrictness proves the fake refuses protocol violations
// instead of answering OK to anything.
func TestIMAPLoopbackServerStrictness(t *testing.T) {
	server := startLoopbackIMAP(t)
	connection, reader := loopbackRawConnect(t, server.address())

	greeting := loopbackRawLine(t, connection, reader)
	if !strings.HasPrefix(greeting, "* OK ") || !strings.Contains(greeting, "[CAPABILITY IMAP4rev1 IDLE]") {
		t.Fatalf("loopback IMAP: greeting %q is not an IMAP4rev1 OK greeting with capabilities", greeting)
	}

	loopbackRawSend(t, connection, "NOOP")
	if line := loopbackRawLine(t, connection, reader); !strings.HasPrefix(line, "* BAD ") {
		t.Fatalf("loopback IMAP: an untagged command produced %q, want an untagged BAD", line)
	}

	// Commands before LOGIN, unknown commands and unsupported FETCH input must be
	// BAD; NOOP and LOGIN must be OK.
	checks := []struct{ send, tag, want string }{
		{"A1 SELECT INBOX", "A1", "BAD"},
		{"A2 BOGUS", "A2", "BAD"},
		{"A3 NOOP", "A3", "OK"},
		{"A4 AUTHENTICATE PLAIN", "A4", "BAD"},
	}
	for _, check := range checks {
		loopbackRawSend(t, connection, check.send)
		if line := loopbackRawLastTagged(t, connection, reader, check.tag); !strings.Contains(line, " "+check.want+" ") {
			t.Fatalf("loopback IMAP: %q produced %q, want a tagged response containing %q", check.send, line, check.want)
		}
	}

	// Wrong password: tagged NO with AUTHENTICATIONFAILED.
	loopbackRawSend(t, connection, `A5 LOGIN "operator@example.com" "wrong-password"`)
	line := loopbackRawLastTagged(t, connection, reader, "A5")
	if !strings.Contains(line, "A5 NO ") || !strings.Contains(line, "AUTHENTICATIONFAILED") || !strings.Contains(line, "authentication failed") {
		t.Fatalf("loopback IMAP: wrong password produced %q, want NO [AUTHENTICATIONFAILED]", line)
	}

	// Correct credentials and a read-write SELECT of the two messages.
	loopbackRawSend(t, connection, `A6 LOGIN "operator@example.com" "loopback-test-password"`)
	if line := loopbackRawLastTagged(t, connection, reader, "A6"); !strings.Contains(line, "A6 OK") {
		t.Fatalf("loopback IMAP: the test credential was rejected: %q", line)
	}
	loopbackRawSend(t, connection, "A7 SELECT INBOX")
	selectLines := strings.Join(loopbackRawTagged(t, connection, reader, "A7"), "\n")
	if !strings.Contains(selectLines, "* 2 EXISTS") || !strings.Contains(selectLines, "* FLAGS (") || !strings.Contains(selectLines, "READ-WRITE") {
		t.Fatalf("loopback IMAP: SELECT responses are incomplete: %q", selectLines)
	}

	loopbackRawSend(t, connection, `A8 LIST "" "*"`)
	listLines := loopbackRawTagged(t, connection, reader, "A8")
	for _, folder := range loopbackFolders {
		found := false
		for _, listLine := range listLines {
			found = found || strings.HasPrefix(listLine, "* LIST ") && strings.Contains(listLine, `"/"`) && strings.Contains(listLine, `"`+folder+`"`)
		}
		if !found {
			t.Fatalf("loopback IMAP: LIST did not return %q; responses=%v", folder, listLines)
		}
	}

	// Out-of-range sequences and unknown items are BAD, not OK.
	loopbackRawSend(t, connection, "A9 FETCH 99:100 (ENVELOPE)")
	if line := loopbackRawLastTagged(t, connection, reader, "A9"); !strings.Contains(line, "A9 BAD ") {
		t.Fatalf("loopback IMAP: an out-of-range sequence set produced %q, want BAD", line)
	}
	loopbackRawSend(t, connection, "A10 FETCH 1:2 (ENVELOPE BOGUSITEM)")
	if line := loopbackRawLastTagged(t, connection, reader, "A10"); !strings.Contains(line, "A10 BAD ") {
		t.Fatalf("loopback IMAP: an unsupported FETCH item produced %q, want BAD", line)
	}

	// IDLE hands over to a continuation request and ends on DONE.
	loopbackRawSend(t, connection, "A11 IDLE")
	if line := loopbackRawLine(t, connection, reader); !strings.HasPrefix(line, "+") {
		t.Fatalf("loopback IMAP: IDLE produced %q, want a continuation request", line)
	}
	loopbackRawSend(t, connection, "DONE")
	if line := loopbackRawLastTagged(t, connection, reader, "A11"); !strings.Contains(line, "A11 OK") {
		t.Fatalf("loopback IMAP: IDLE after DONE produced %q, want OK", line)
	}

	// LOGOUT sends BYE and closes the connection.
	loopbackRawSend(t, connection, "A12 LOGOUT")
	if !strings.Contains(strings.Join(loopbackRawTagged(t, connection, reader, "A12"), "\n"), "* BYE ") {
		t.Fatal("loopback IMAP: LOGOUT did not send an untagged BYE")
	}
	_ = connection.SetReadDeadline(time.Now().Add(loopbackIMAPTimeout))
	if _, err := reader.ReadString('\n'); err == nil {
		t.Fatal("loopback IMAP: the connection stayed open after LOGOUT")
	}

	attempts := server.loginAttempts()
	if len(attempts) != 2 || attempts[0].accepted || !attempts[1].accepted {
		t.Fatalf("loopback IMAP: login attempts %+v, want one rejected then one accepted", attempts)
	}
}

// TestIMAPLoopbackServiceFailsClosed drives the real mailbox.Service against the
// plaintext listener: the production client must refuse to speak plaintext IMAP and
// must never write the credential to the socket.
func TestIMAPLoopbackServiceFailsClosed(t *testing.T) {
	server := startLoopbackIMAP(t)
	service := newLoopbackService(t, server)
	if _, err := service.LoadConfig(); err != nil {
		t.Fatalf("mailbox: LoadConfig rejected the loopback configuration: %v", err)
	}
	loopbackRequireTLSRefusal(t, server, service)
	loopbackWaitFor(t, "the client's TLS ClientHello on the plaintext listener", server.sawPlaintextTLSHello)
	if attempts := server.loginAttempts(); len(attempts) != 0 {
		t.Fatalf("mailbox: the plaintext fake server received %d LOGIN attempts: the credential left the client in plaintext", len(attempts))
	}
	if commands := server.commands(); len(commands) != 0 {
		t.Fatalf("mailbox: the plaintext fake server received IMAP commands %v; the client must not speak plaintext IMAP", commands)
	}
}

// TestIMAPLoopbackProductionTLSConfigTrustsOnlySystemRoots pins the production TLS
// configuration. It trusts only the operating-system roots (RootCAs is nil), so the
// loopback positive path must inject the test CA through imapDialTLS; production
// stays on the verified default and must not silently gain a RootCAs override.
func TestIMAPLoopbackProductionTLSConfigTrustsOnlySystemRoots(t *testing.T) {
	config := tlsConfig("imap.example.com")
	if config == nil || config.ServerName != "imap.example.com" || config.MinVersion != tls.VersionTLS12 || config.InsecureSkipVerify {
		t.Fatalf("mailbox: tlsConfig = %+v, want ServerName imap.example.com, TLS 1.2 minimum and verification enabled", config)
	}
	if config.RootCAs != nil {
		t.Fatal("mailbox: tlsConfig now supplies RootCAs; the loopback TLS gap changed and the positive Service path may be testable")
	}
}

// newLoopbackService builds the real mailbox.Service with the real vault and sealed
// config, pointed at the fake server's loopback port.
func newLoopbackService(t *testing.T, server *loopbackIMAPServer) *Service {
	t.Helper()
	_, portText, err := net.SplitHostPort(server.address())
	if err != nil {
		t.Fatalf("mailbox: cannot read the fake server port from %q: %v", server.address(), err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("mailbox: fake server port %q is not a number: %v", portText, err)
	}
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
	if err := service.SaveConfig(config, loopbackIMAPPassword); err != nil {
		t.Fatalf("mailbox: cannot save the loopback mail configuration: %v", err)
	}
	loaded, err := service.LoadConfig()
	if err != nil {
		t.Fatalf("mailbox: LoadConfig rejected the saved loopback configuration: %v", err)
	}
	if loaded.IMAPHost != config.IMAPHost || loaded.IMAPPort != config.IMAPPort || loaded.Username != loopbackIMAPUser {
		t.Fatalf("mailbox: LoadConfig round trip changed the IMAP target: %+v", loaded)
	}
	return service
}

// loopbackRequireTLSRefusal asserts that every IMAP-using Service method fails fast
// with the production TLS error, bounded by the test timeout, and never reports a
// silent success against an endpoint it did not authenticate.
func loopbackRequireTLSRefusal(t *testing.T, server *loopbackIMAPServer, service *Service) {
	t.Helper()
	calls := []struct {
		name   string
		invoke func() error
	}{
		{"TestConnection", service.TestConnection},
		{"ListMessages", func() error { _, err := service.ListMessages(5); return err }},
		{"ListFolders", func() error { _, err := service.ListFolders(); return err }},
	}
	for _, call := range calls {
		done := make(chan error, 1)
		go func() { done <- call.invoke() }()
		var err error
		select {
		case err = <-done:
		case <-time.After(loopbackIMAPTimeout):
			server.Close()
			t.Fatalf("mailbox: %s did not return within %s; the live IMAP path must fail closed instead of hanging", call.name, loopbackIMAPTimeout)
		}
		if err == nil {
			t.Fatalf("mailbox: %s succeeded against a loopback IMAP endpoint whose TLS trust cannot be established", call.name)
		}
		if err.Error() != "secure IMAP connection failed" {
			t.Fatalf("mailbox: %s returned %q, want %q", call.name, err.Error(), "secure IMAP connection failed")
		}
	}
}

func loopbackWaitFor(t *testing.T, description string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(loopbackIMAPTimeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("loopback IMAP: the fake server never observed %s within %s", description, loopbackIMAPTimeout)
}

func loopbackCommandCount(commands []string, name string) int {
	count := 0
	for _, command := range commands {
		if command == name {
			count++
		}
	}
	return count
}

func loopbackListFolders(t *testing.T, client *imapclient.Client) []*imap.MailboxInfo {
	t.Helper()
	channel := make(chan *imap.MailboxInfo, 16)
	if err := client.List("", "*", channel); err != nil {
		t.Fatalf("loopback IMAP: LIST failed: %v", err)
	}
	folders := make([]*imap.MailboxInfo, 0, len(loopbackFolders))
	for folder := range channel {
		folders = append(folders, folder)
	}
	return folders
}

func loopbackFetchMessages(t *testing.T, client *imapclient.Client, sequence *imap.SeqSet, items []imap.FetchItem) []*imap.Message {
	t.Helper()
	channel := make(chan *imap.Message, 16)
	if err := client.Fetch(sequence, items, channel); err != nil {
		t.Fatalf("loopback IMAP: FETCH %v failed: %v", items, err)
	}
	messages := make([]*imap.Message, 0, len(items))
	for message := range channel {
		if message != nil {
			messages = append(messages, message)
		}
	}
	return messages
}

func loopbackRawConnect(t *testing.T, address string) (net.Conn, *bufio.Reader) {
	t.Helper()
	connection, err := net.DialTimeout("tcp", address, loopbackIMAPTimeout)
	if err != nil {
		t.Fatalf("loopback IMAP: cannot dial the fake server at %s: %v", address, err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	return connection, bufio.NewReader(connection)
}

func loopbackRawSend(t *testing.T, connection net.Conn, line string) {
	t.Helper()
	_ = connection.SetWriteDeadline(time.Now().Add(loopbackIMAPTimeout))
	if _, err := connection.Write([]byte(line + "\r\n")); err != nil {
		t.Fatalf("loopback IMAP: cannot send %q: %v", line, err)
	}
}

func loopbackRawLine(t *testing.T, connection net.Conn, reader *bufio.Reader) string {
	t.Helper()
	_ = connection.SetReadDeadline(time.Now().Add(loopbackIMAPTimeout))
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("loopback IMAP: cannot read a response line: %v", err)
	}
	return strings.TrimRight(line, "\r\n")
}

func loopbackRawLastTagged(t *testing.T, connection net.Conn, reader *bufio.Reader, tag string) string {
	t.Helper()
	lines := loopbackRawTagged(t, connection, reader, tag)
	return lines[len(lines)-1]
}

func loopbackRawTagged(t *testing.T, connection net.Conn, reader *bufio.Reader, tag string) []string {
	t.Helper()
	lines := make([]string, 0, 8)
	for {
		lines = append(lines, loopbackRawLine(t, connection, reader))
		if last := lines[len(lines)-1]; strings.HasPrefix(last, tag+" ") {
			return lines
		}
		if len(lines) > 100 {
			t.Fatalf("loopback IMAP: no tagged completion for %s after %d response lines", tag, len(lines))
		}
	}
}
