package mailbox

// REAL Service.CreateFolder and Service.MoveMessage over verified TLS loopback.
//
// Transport: exactly the setup from imap_loopback_tls_test.go. The production
// imapDialTLS seam is replaced for the test only with a real tls.DialWithDialer
// whose RootCAs contain a CA generated inside the test; verification stays enabled
// and nothing is installed into the host trust store. The fake IMAP server's
// CREATE and UID MOVE handlers live in imap_fake_ext_test.go.
//
// IMAP STARTTLS is not exercised because production has no IMAP STARTTLS path:
// service_sync.go always dials implicit TLS through imapclient.DialWithDialerTLS.
// A STARTTLS branch exists only for SMTP (openSMTP in service_send.go) and is
// covered by smtp_loopback_test.go.
//
// VERIFIED HERE
//
//  1. CreateFolder creates the mailbox server-side (LIST through the real Service
//     sees it), rejects a duplicate create, and rejects INBOX/invalid names before
//     dialing: no connection, no CREATE command.
//  2. MoveMessage selects INBOX and sends the RFC 6851 UID MOVE extension (the fake
//     advertises MOVE, and no COPY/STORE/EXPUNGE fallback is observed). The message
//     leaves the source folder and arrives in the destination with its Message-ID
//     intact; the next real IMAP fetch sees the reduced INBOX.
//  3. Server-side rejections are hard errors, not silent success: a nonexistent
//     destination (NO [TRYCREATE]), a nonexistent UID (NO [NONEXISTENT]) and a
//     nonexistent source folder all fail, and a failed move leaves the mailbox
//     unchanged. Invalid move requests never dial.
import (
	"slices"
	"strings"
	"testing"
)

// loopbackCreatedFolder contains a space, so the real go-imap client must quote the
// mailbox name on CREATE and on UID MOVE; the fake parses quoted astrings.
const loopbackCreatedFolder = "Projects 2026"

// TestIMAPLoopbackCreateFolder drives the real CreateFolder through the production
// dial/TLS path and asserts the server-side result.
func TestIMAPLoopbackCreateFolder(t *testing.T) {
	server, proxy, service := loopbackTLSService(t, loopbackIMAPPassword)

	if err := loopbackBoundedError(t, server, "CreateFolder", func() error {
		return service.CreateFolder(loopbackCreatedFolder)
	}); err != nil {
		t.Fatalf("mailbox: CreateFolder against the loopback TLS IMAP server failed: %v", err)
	}
	if !server.folderExists(loopbackCreatedFolder) {
		t.Fatalf("mailbox: CreateFolder returned success but the fake IMAP server has no folder %q; folders=%v", loopbackCreatedFolder, server.folderNames())
	}
	if !slices.Contains(server.folderNames(), loopbackCreatedFolder) {
		t.Fatalf("mailbox: created folder is missing from the server's folder order; folders=%v", server.folderNames())
	}
	creates := server.createAttempts()
	if len(creates) != 1 || !creates[0].accepted || creates[0].name != loopbackCreatedFolder {
		t.Fatalf("mailbox: the fake IMAP server recorded CREATE attempts %+v, want one accepted %q", creates, loopbackCreatedFolder)
	}

	// The real LIST path must show the folder the real CREATE created.
	folders, err := service.ListFolders()
	if err != nil {
		t.Fatalf("mailbox: ListFolders after CreateFolder failed: %v", err)
	}
	found := false
	for _, folder := range folders {
		found = found || folder.Name == loopbackCreatedFolder
	}
	if !found {
		t.Fatalf("mailbox: ListFolders does not list the created folder %q: %+v", loopbackCreatedFolder, folders)
	}

	// A duplicate CREATE is a server-side NO and must surface as a hard error.
	duplicateErr := loopbackBoundedError(t, server, "duplicate CreateFolder", func() error {
		return service.CreateFolder(loopbackCreatedFolder)
	})
	if duplicateErr == nil || duplicateErr.Error() != "IMAP folder creation failed" {
		t.Fatalf("mailbox: duplicate CreateFolder returned %v, want %q", duplicateErr, "IMAP folder creation failed")
	}
	if attempts := server.createAttempts(); len(attempts) != 2 || attempts[1].accepted {
		t.Fatalf("mailbox: duplicate CREATE attempts %+v, want a second, rejected attempt", attempts)
	}

	if handshakes := proxy.handshakeCount(); handshakes < 3 {
		t.Fatalf("mailbox: only %d TLS handshakes reached the loopback IMAP listener; each CreateFolder/ListFolders call must connect over TLS", handshakes)
	}
	if failures := proxy.handshakeFailures(); len(failures) != 0 {
		t.Fatalf("mailbox: TLS handshake failures on the loopback IMAP listener: %v", failures)
	}
	if count := loopbackCommandCount(server.commands(), "CREATE"); count != 2 {
		t.Fatalf("mailbox: the fake IMAP server saw %d CREATE commands, want 2; observed=%v", count, server.commands())
	}

	// Invalid names are rejected by production validation: no socket, no CREATE.
	acceptedBefore := server.acceptedConnections()
	for _, invalid := range []string{"", "INBOX", "inbox", "line\r\nbreak", "nul\x00name", strings.Repeat("x", 241)} {
		err := service.CreateFolder(invalid)
		if err == nil || err.Error() != "mail folder is invalid" {
			t.Fatalf("mailbox: CreateFolder(%q) returned %v, want %q", invalid, err, "mail folder is invalid")
		}
	}
	if acceptedAfter := server.acceptedConnections(); acceptedAfter != acceptedBefore {
		t.Fatalf("mailbox: invalid folder names opened %d IMAP connection(s); validation must reject them before dialing", acceptedAfter-acceptedBefore)
	}
	if count := loopbackCommandCount(server.commands(), "CREATE"); count != 2 {
		t.Fatalf("mailbox: invalid folder names reached the server: %d CREATE commands observed", count)
	}
}

// TestIMAPLoopbackMoveMessage drives the real MoveMessage (RFC 6851 UID MOVE) over
// the TLS loopback and asserts both the wire command and the resulting server state.
func TestIMAPLoopbackMoveMessage(t *testing.T) {
	server, _, service := loopbackTLSService(t, loopbackIMAPPassword)

	if err := loopbackBoundedError(t, server, "CreateFolder", func() error {
		return service.CreateFolder(loopbackCreatedFolder)
	}); err != nil {
		t.Fatalf("mailbox: cannot create the move destination over the loopback TLS IMAP server: %v", err)
	}
	suiteInbox := loopbackInbox()
	movedUID := suiteInbox[1].uid // UID 102, the older INBOX message

	if err := loopbackBoundedError(t, server, "MoveMessage", func() error {
		return service.MoveMessage("INBOX", movedUID, loopbackCreatedFolder)
	}); err != nil {
		t.Fatalf("mailbox: MoveMessage(INBOX, %d, %q) failed: %v", movedUID, loopbackCreatedFolder, err)
	}
	if server.hasMessage("INBOX", movedUID) {
		t.Fatalf("mailbox: UID %d is still in INBOX after MoveMessage returned success", movedUID)
	}
	moved := server.folderMessages(loopbackCreatedFolder)
	if len(moved) != 1 || moved[0].uid != movedUID {
		t.Fatalf("mailbox: destination folder %q holds %+v, want exactly UID %d", loopbackCreatedFolder, moved, movedUID)
	}
	if moved[0].messageID != suiteInbox[1].messageID || moved[0].subject != suiteInbox[1].subject {
		t.Fatalf("mailbox: the moved message lost its identity: %+v", moved[0])
	}
	if moved[0].fromAddress != suiteInbox[1].fromAddress || moved[0].bodyText != suiteInbox[1].bodyText {
		t.Fatalf("mailbox: the moved message body/sender changed: %+v", moved[0])
	}

	// Wire evidence: the client sent UID MOVE (MOVE capability), not the
	// COPY/STORE/EXPUNGE fallback.
	commands := server.commands()
	if count := loopbackCommandCount(commands, "UID"); count != 1 {
		t.Fatalf("mailbox: the fake IMAP server saw %d UID commands, want exactly 1 UID MOVE; observed=%v", count, commands)
	}
	for _, fallback := range []string{"COPY", "STORE", "EXPUNGE"} {
		if count := loopbackCommandCount(commands, fallback); count != 0 {
			t.Fatalf("mailbox: MoveMessage used the %s fallback path (%d times); the fake advertises MOVE and UID MOVE must be used", fallback, count)
		}
	}
	if count := loopbackCommandCount(commands, "MOVE"); count != 0 {
		t.Fatalf("mailbox: saw %d bare MOVE commands; MoveMessage must send UID MOVE; observed=%v", count, commands)
	}
	moves := server.moveAttempts()
	if len(moves) != 1 {
		t.Fatalf("mailbox: the fake IMAP server recorded %d move attempts, want 1: %+v", len(moves), moves)
	}
	move := moves[0]
	if !move.accepted || move.selected != "INBOX" || move.dest != loopbackCreatedFolder || !slices.Equal(move.uids, []uint32{movedUID}) {
		t.Fatalf("mailbox: server-side MOVE evidence %+v, want accepted INBOX UID %d -> %q", move, movedUID, loopbackCreatedFolder)
	}

	// The next real fetch must see the reduced INBOX: the move was not only an OK.
	messages, err := service.ListMessages(10)
	if err != nil {
		t.Fatalf("mailbox: ListMessages after MoveMessage failed: %v", err)
	}
	if len(messages) != 1 || messages[0].UID != suiteInbox[0].uid {
		t.Fatalf("mailbox: INBOX after the move holds %+v, want only UID %d", messages, suiteInbox[0].uid)
	}

	// Nonexistent destination: tagged NO [TRYCREATE] becomes a hard error, and the
	// failed move must not mutate the source folder.
	destinationErr := loopbackBoundedError(t, server, "MoveMessage to nonexistent folder", func() error {
		return service.MoveMessage("INBOX", suiteInbox[0].uid, "Ghost")
	})
	if destinationErr == nil || destinationErr.Error() != "IMAP message move failed" {
		t.Fatalf("mailbox: MoveMessage to a nonexistent folder returned %v, want %q", destinationErr, "IMAP message move failed")
	}
	if !server.hasMessage("INBOX", suiteInbox[0].uid) {
		t.Fatalf("mailbox: a rejected move removed UID %d from INBOX", suiteInbox[0].uid)
	}
	if last := lastMoveAttempt(t, server); last.accepted || last.code != "TRYCREATE" {
		t.Fatalf("mailbox: rejected-destination move attempt %+v, want code TRYCREATE", last)
	}

	// Nonexistent UID in an existing folder: tagged NO [NONEXISTENT], hard error.
	uidErr := loopbackBoundedError(t, server, "MoveMessage with unknown UID", func() error {
		return service.MoveMessage("INBOX", 999, loopbackCreatedFolder)
	})
	if uidErr == nil || uidErr.Error() != "IMAP message move failed" {
		t.Fatalf("mailbox: MoveMessage of UID 999 returned %v, want %q", uidErr, "IMAP message move failed")
	}
	if last := lastMoveAttempt(t, server); last.accepted || last.code != "NONEXISTENT" {
		t.Fatalf("mailbox: unknown-UID move attempt %+v, want code NONEXISTENT", last)
	}

	// Nonexistent source folder fails at SELECT, before any MOVE reaches the server.
	sourceErr := loopbackBoundedError(t, server, "MoveMessage from nonexistent folder", func() error {
		return service.MoveMessage("Ghost", suiteInbox[0].uid, loopbackCreatedFolder)
	})
	if sourceErr == nil || sourceErr.Error() != "IMAP folder selection failed" {
		t.Fatalf("mailbox: MoveMessage from a nonexistent folder returned %v, want %q", sourceErr, "IMAP folder selection failed")
	}

	// Invalid requests are rejected before dialing: no connection, no command.
	acceptedBefore := server.acceptedConnections()
	if err := service.MoveMessage("INBOX", 0, loopbackCreatedFolder); err == nil || err.Error() != "mail move request is invalid" {
		t.Fatalf("mailbox: MoveMessage with UID 0 returned %v, want %q", err, "mail move request is invalid")
	}
	for _, invalid := range []struct {
		folder, destination string
		uid                 uint32
	}{
		{"INBOX", "", suiteInbox[0].uid},
		{"", loopbackCreatedFolder, suiteInbox[0].uid},
		{"INBOX", "bad\r\nname", suiteInbox[0].uid},
	} {
		err := service.MoveMessage(invalid.folder, invalid.uid, invalid.destination)
		if err == nil || err.Error() != "mail move request is invalid" {
			t.Fatalf("mailbox: MoveMessage(%q, %d, %q) returned %v, want %q", invalid.folder, invalid.uid, invalid.destination, err, "mail move request is invalid")
		}
	}
	if acceptedAfter := server.acceptedConnections(); acceptedAfter != acceptedBefore {
		t.Fatalf("mailbox: invalid move requests opened %d IMAP connection(s); validation must reject them before dialing", acceptedAfter-acceptedBefore)
	}

	// Three MOVE commands reached the server over TLS: one accepted move and the two
	// server-rejected ones above.
	if count := loopbackCommandCount(server.commands(), "UID"); count != 3 {
		t.Fatalf("mailbox: the fake IMAP server saw %d UID commands, want 3; observed=%v", count, server.commands())
	}
}

// lastMoveAttempt returns the most recent server-recorded move attempt or fails.
func lastMoveAttempt(t *testing.T, server *loopbackIMAPServer) loopbackMoveAttempt {
	t.Helper()
	attempts := server.moveAttempts()
	if len(attempts) == 0 {
		t.Fatal("mailbox: the fake IMAP server recorded no move attempt")
	}
	return attempts[len(attempts)-1]
}
