package mailbox

// Test-only minimal IMAP4rev1 server for imap_loopback_test.go. It serves exactly
// the surface the mailbox engine needs and answers everything else with a tagged
// NO/BAD; a wrong password is NO [AUTHENTICATIONFAILED]. A partial fetch is answered
// as BODY[]<0> with the literal last, because go-imap matches the requested section
// including its partial marker. The wire format is hand-written RFC 3501 ASCII, and
// the listener is plaintext on purpose: the real client must refuse it.
import (
	"bufio"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	loopbackIMAPUser      = "operator@example.com"
	loopbackIMAPPassword  = "loopback-test-password"
	loopbackIMAPDelimiter = "/"
	loopbackIMAPTimeout   = 5 * time.Second
)

var loopbackFolders = []string{"INBOX", "Archive", "Sent", "Trash"}

type loopbackIMAPState int

const (
	loopbackNotAuthenticated loopbackIMAPState = iota
	loopbackAuthenticated
	loopbackSelected
)

type loopbackLoginAttempt struct {
	username, password string
	accepted           bool
}
type loopbackMail struct {
	seqNum, uid                   uint32
	flags                         []string
	envelopeDate, internalDate    time.Time
	fromName, fromAddress         string
	subject, messageID, inReplyTo string
	bodyText, preview             string
	messageBytes                  []byte
	lines                         uint32
}

// loopbackInbox is the single source of truth for the fixture; the tests compare
// against it instead of restating literals.
func loopbackInbox() []loopbackMail {
	mails := []loopbackMail{
		{
			seqNum: 1, uid: 101, flags: []string{"\\Seen"},
			envelopeDate: time.Date(2026, 11, 28, 9, 15, 0, 0, time.UTC),
			internalDate: time.Date(2026, 11, 28, 9, 15, 37, 0, time.UTC),
			fromName:     "Ada Lindqvist", fromAddress: "ada.lindqvist@example.org",
			subject: "Quarterly numbers are ready", messageID: "<q3-2026@example.org>",
			bodyText: "Quarterly numbers are attached. Please review before Friday.\r\n",
			preview:  "Quarterly numbers are attached. Please review before Friday.",
		},
		{
			seqNum: 2, uid: 102, flags: []string{},
			envelopeDate: time.Date(2026, 11, 27, 18, 40, 0, 0, time.UTC),
			internalDate: time.Date(2026, 11, 27, 18, 40, 12, 0, time.UTC),
			fromName:     "Tomas Weber", fromAddress: "tomas.weber@example.net",
			subject: "Status meeting moved to 10:00", messageID: "<status-20261127@example.net>",
			inReplyTo: "<q3-2026@example.org>",
			bodyText:  "Status meeting moved to 10:00.\r\nRoom 4.\r\n",
			preview:   "Status meeting moved to 10:00.\nRoom 4.",
		},
	}
	for index := range mails {
		mails[index].lines = uint32(strings.Count(mails[index].bodyText, "\r\n"))
		mails[index].messageBytes = loopbackComposeMessage(mails[index])
	}
	return mails
}
func loopbackComposeMessage(mail loopbackMail) []byte {
	var builder strings.Builder
	fmt.Fprintf(&builder, "From: %s <%s>\r\nTo: operator@example.com\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: %s\r\n",
		mail.fromName, mail.fromAddress, mail.subject, mail.envelopeDate.Format(time.RFC1123Z), mail.messageID)
	if mail.inReplyTo != "" {
		fmt.Fprintf(&builder, "In-Reply-To: %s\r\n", mail.inReplyTo)
	}
	builder.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 7bit\r\n\r\n")
	builder.WriteString(mail.bodyText)
	return []byte(builder.String())
}

type loopbackIMAPServer struct {
	listener    net.Listener
	state       *loopbackIMAPMailState
	mu          sync.Mutex
	connections map[net.Conn]struct{}
	observed    []string
	logins      []loopbackLoginAttempt
	accepts     int
	plaintext   bool
	closed      bool
	wg          sync.WaitGroup
	closeOnce   sync.Once
}

func startLoopbackIMAP(t *testing.T) *loopbackIMAPServer {
	t.Helper()
	server := &loopbackIMAPServer{state: newLoopbackIMAPMailState(loopbackInbox(), loopbackFolders), connections: map[net.Conn]struct{}{}}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("loopback IMAP: cannot listen on 127.0.0.1: %v", err)
	}
	server.listener = listener
	server.wg.Add(1)
	go server.acceptLoop()
	t.Cleanup(server.Close)
	return server
}
func (s *loopbackIMAPServer) address() string { return s.listener.Addr().String() }

// Close stops the listener, closes every accepted connection and joins every server
// goroutine, so a failed test cannot leave one behind.
func (s *loopbackIMAPServer) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		connections := make([]net.Conn, 0, len(s.connections))
		for connection := range s.connections {
			connections = append(connections, connection)
		}
		s.mu.Unlock()
		_ = s.listener.Close()
		for _, connection := range connections {
			_ = connection.Close()
		}
		s.wg.Wait()
	})
}
func (s *loopbackIMAPServer) acceptLoop() {
	defer s.wg.Done()
	for {
		connection, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = connection.Close()
			return
		}
		s.connections[connection] = struct{}{}
		s.accepts++
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			defer s.forgetConnection(connection)
			s.serve(connection)
		}()
	}
}
func (s *loopbackIMAPServer) forgetConnection(connection net.Conn) {
	s.mu.Lock()
	delete(s.connections, connection)
	s.mu.Unlock()
	_ = connection.Close()
}
func (s *loopbackIMAPServer) serve(connection net.Conn) {
	reader, writer := bufio.NewReader(connection), bufio.NewWriter(connection)
	writer.WriteString("* OK [CAPABILITY IMAP4rev1 IDLE] loopback fake IMAP4rev1 server ready\r\n")
	writer.Flush()
	state, selected := loopbackNotAuthenticated, ""
	for {
		_ = connection.SetReadDeadline(time.Now().Add(loopbackIMAPTimeout))
		first, err := reader.Peek(1)
		if err != nil {
			return
		}
		// A TLS ClientHello on the plaintext listener means the client refused to
		// speak plaintext IMAP; record it instead of faking an IMAP session.
		if first[0] == 0x16 {
			s.mu.Lock()
			s.plaintext = true
			s.mu.Unlock()
			return
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		if s.handleCommand(writer, reader, connection, strings.TrimRight(line, "\r\n"), &state, &selected) {
			return
		}
	}
}

// handleCommand returns true when the connection must be closed.
func (s *loopbackIMAPServer) handleCommand(writer *bufio.Writer, reader *bufio.Reader, connection net.Conn, line string, state *loopbackIMAPState, selected *string) bool {
	space := strings.IndexByte(line, ' ')
	if space <= 0 {
		writer.WriteString("* BAD commands must carry a tag\r\n")
		writer.Flush()
		return false
	}
	tag, rest := line[:space], strings.TrimSpace(line[space+1:])
	name, arguments := rest, ""
	if index := strings.IndexByte(rest, ' '); index >= 0 {
		name, arguments = rest[:index], strings.TrimSpace(rest[index+1:])
	}
	name = strings.ToUpper(name)
	s.mu.Lock()
	s.observed = append(s.observed, name)
	s.mu.Unlock()
	switch name {
	case "CAPABILITY":
		fmt.Fprintf(writer, "* CAPABILITY IMAP4rev1 IDLE MOVE\r\n%s OK CAPABILITY completed\r\n", tag)
	case "NOOP":
		fmt.Fprintf(writer, "%s OK NOOP completed\r\n", tag)
	case "LOGOUT":
		fmt.Fprintf(writer, "* BYE loopback fake IMAP server signing off\r\n%s OK LOGOUT completed\r\n", tag)
		writer.Flush()
		return true
	case "LOGIN":
		s.handleLogin(writer, tag, arguments, state)
	case "SELECT", "EXAMINE":
		s.handleSelect(writer, tag, name, arguments, state, selected)
	case "LIST":
		s.handleList(writer, tag, arguments, state)
	case "FETCH":
		s.handleFetch(writer, tag, arguments, state, selected)
	case "IDLE":
		s.handleIdle(writer, reader, connection, tag, state)
	case "CREATE":
		s.handleCreate(writer, tag, arguments, state)
	case "UID":
		s.handleUid(writer, tag, arguments, state, selected)
	case "AUTHENTICATE", "STARTTLS", "STORE", "COPY", "MOVE", "DELETE", "RENAME", "SUBSCRIBE", "UNSUBSCRIBE", "EXPUNGE":
		fmt.Fprintf(writer, "%s BAD command %s is not implemented by the loopback fake server\r\n", tag, name)
	default:
		fmt.Fprintf(writer, "%s BAD unknown command %s\r\n", tag, name)
	}
	writer.Flush()
	return false
}
func (s *loopbackIMAPServer) handleLogin(writer *bufio.Writer, tag, arguments string, state *loopbackIMAPState) {
	if *state != loopbackNotAuthenticated {
		fmt.Fprintf(writer, "%s BAD LOGIN is not permitted in the current state\r\n", tag)
		return
	}
	tokens, ok := loopbackTokenize(arguments)
	if !ok || len(tokens) != 2 {
		fmt.Fprintf(writer, "%s BAD LOGIN requires a username and a password\r\n", tag)
		return
	}
	accepted := tokens[0] == loopbackIMAPUser && tokens[1] == loopbackIMAPPassword
	s.mu.Lock()
	s.logins = append(s.logins, loopbackLoginAttempt{username: tokens[0], password: tokens[1], accepted: accepted})
	s.mu.Unlock()
	if !accepted {
		fmt.Fprintf(writer, "%s NO [AUTHENTICATIONFAILED] authentication failed: invalid credentials\r\n", tag)
		return
	}
	*state = loopbackAuthenticated
	fmt.Fprintf(writer, "%s OK LOGIN completed\r\n", tag)
}
func (s *loopbackIMAPServer) handleSelect(writer *bufio.Writer, tag, name, arguments string, state *loopbackIMAPState, selected *string) {
	if *state == loopbackNotAuthenticated {
		fmt.Fprintf(writer, "%s BAD %s is not permitted before LOGIN\r\n", tag, name)
		return
	}
	tokens, ok := loopbackTokenize(arguments)
	if !ok || len(tokens) != 1 {
		fmt.Fprintf(writer, "%s BAD %s requires exactly one mailbox name\r\n", tag, name)
		return
	}
	if !s.state.folderExists(tokens[0]) {
		fmt.Fprintf(writer, "%s NO [NONEXISTENT] no such mailbox %s\r\n", tag, tokens[0])
		return
	}
	*state, *selected = loopbackSelected, tokens[0]
	count := s.state.messageCount(tokens[0])
	fmt.Fprintf(writer, "* %d EXISTS\r\n* 0 RECENT\r\n* FLAGS (\\Answered \\Flagged \\Deleted \\Seen \\Draft)\r\n", count)
	writer.WriteString("* OK [UIDVALIDITY 20260101] UIDs valid\r\n* OK [UIDNEXT 103] Predicted next UID\r\n")
	writer.WriteString("* OK [PERMANENTFLAGS (\\Answered \\Flagged \\Deleted \\Seen \\Draft \\*)] Flags permitted\r\n")
	code, info := "READ-WRITE", "SELECT completed"
	if name == "EXAMINE" {
		code, info = "READ-ONLY", "EXAMINE completed"
	}
	fmt.Fprintf(writer, "%s OK [%s] %s\r\n", tag, code, info)
}
func (s *loopbackIMAPServer) handleList(writer *bufio.Writer, tag, arguments string, state *loopbackIMAPState) {
	if *state == loopbackNotAuthenticated {
		fmt.Fprintf(writer, "%s BAD LIST is not permitted before LOGIN\r\n", tag)
		return
	}
	if tokens, ok := loopbackTokenize(arguments); !ok || len(tokens) != 2 {
		fmt.Fprintf(writer, "%s BAD LIST requires a reference and a mailbox pattern\r\n", tag)
		return
	}
	for _, folder := range s.state.folderNames() {
		fmt.Fprintf(writer, "* LIST (\\HasNoChildren) \"/\" %s\r\n", strconv.Quote(folder))
	}
	fmt.Fprintf(writer, "%s OK LIST completed\r\n", tag)
}
func (s *loopbackIMAPServer) handleFetch(writer *bufio.Writer, tag, arguments string, state *loopbackIMAPState, selected *string) {
	if *state != loopbackSelected {
		fmt.Fprintf(writer, "%s BAD FETCH requires a selected mailbox\r\n", tag)
		return
	}
	space := strings.IndexByte(arguments, ' ')
	if space <= 0 {
		fmt.Fprintf(writer, "%s BAD FETCH requires a sequence set and an item list\r\n", tag)
		return
	}
	highest := s.state.messageCount(*selected)
	sequences, ok := loopbackSequenceNumbers(arguments[:space], uint32(highest))
	if !ok {
		fmt.Fprintf(writer, "%s BAD invalid sequence set %s\r\n", tag, arguments[:space])
		return
	}
	itemText := strings.TrimSpace(arguments[space+1:])
	items := strings.Fields(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(itemText, "("), ")")))
	if !strings.HasPrefix(itemText, "(") || !strings.HasSuffix(itemText, ")") || !loopbackFetchItemsSupported(items) {
		fmt.Fprintf(writer, "%s BAD invalid or unsupported FETCH item list\r\n", tag)
		return
	}
	for _, sequence := range sequences {
		mail, found := s.state.messageAt(*selected, sequence)
		if !found {
			fmt.Fprintf(writer, "%s NO no such message\r\n", tag)
			return
		}
		s.writeFetch(writer, mail, items)
	}
	fmt.Fprintf(writer, "%s OK FETCH completed\r\n", tag)
}
func (s *loopbackIMAPServer) handleIdle(writer *bufio.Writer, reader *bufio.Reader, connection net.Conn, tag string, state *loopbackIMAPState) {
	if *state == loopbackNotAuthenticated {
		fmt.Fprintf(writer, "%s BAD IDLE is not permitted before LOGIN\r\n", tag)
		return
	}
	writer.WriteString("+ idling\r\n")
	writer.Flush()
	_ = connection.SetReadDeadline(time.Now().Add(loopbackIMAPTimeout))
	line, err := reader.ReadString('\n')
	if err != nil {
		return
	}
	if strings.ToUpper(strings.TrimRight(line, "\r\n")) != "DONE" {
		fmt.Fprintf(writer, "%s BAD IDLE terminated only accepts DONE\r\n", tag)
		return
	}
	fmt.Fprintf(writer, "%s OK IDLE terminated\r\n", tag)
}

// writeFetch answers one FETCH; the body literal is served last (what the tests
// request), so headers are written before the octets.
func (s *loopbackIMAPServer) writeFetch(writer *bufio.Writer, mail loopbackMail, items []string) {
	parts := make([]string, 0, len(items))
	var literal []byte
	for _, item := range items {
		switch strings.ToUpper(item) {
		case "ENVELOPE":
			parts = append(parts, "ENVELOPE ("+loopbackEnvelope(mail)+")")
		case "FLAGS":
			parts = append(parts, "FLAGS ("+strings.Join(mail.flags, " ")+")")
		case "UID":
			parts = append(parts, fmt.Sprintf("UID %d", mail.uid))
		case "INTERNALDATE":
			parts = append(parts, "INTERNALDATE "+strconv.Quote(mail.internalDate.Format("_2-Jan-2006 15:04:05 -0700")))
		case "RFC822.SIZE":
			parts = append(parts, fmt.Sprintf("RFC822.SIZE %d", len(mail.messageBytes)))
		case "BODYSTRUCTURE":
			parts = append(parts, fmt.Sprintf("BODYSTRUCTURE (\"text\" \"plain\" (\"charset\" \"utf-8\") NIL NIL \"7bit\" %d %d)", len(mail.bodyText), mail.lines))
		default:
			key, from, _ := loopbackBodySection(item)
			literal = mail.messageBytes[min(from, len(mail.messageBytes)):]
			parts = append(parts, fmt.Sprintf("%s {%d}\r\n", key, len(literal)))
		}
	}
	fmt.Fprintf(writer, "* %d FETCH (%s", mail.seqNum, strings.Join(parts, " "))
	writer.Write(literal)
	writer.WriteString(")\r\n")
}
func loopbackEnvelope(mail loopbackMail) string {
	mailboxName, host, _ := strings.Cut(mail.fromAddress, "@")
	from := fmt.Sprintf("((%s NIL %s %s))", strconv.Quote(mail.fromName), strconv.Quote(mailboxName), strconv.Quote(host))
	replyTo := "NIL"
	if mail.inReplyTo != "" {
		replyTo = strconv.Quote(mail.inReplyTo)
	}
	return fmt.Sprintf("%s %s %s NIL NIL ((NIL NIL \"operator\" \"example.com\")) NIL NIL %s %s",
		strconv.Quote(mail.envelopeDate.Format("Mon, 02 Jan 2006 15:04:05 -0700")), strconv.Quote(mail.subject), from, replyTo, strconv.Quote(mail.messageID))
}
func loopbackBodySection(item string) (string, int, bool) {
	upper := strings.ToUpper(item)
	open, close := strings.IndexByte(upper, '['), strings.IndexByte(upper, ']')
	if open < 0 || close <= open || upper[open:close+1] != "[]" {
		return "", 0, false
	}
	suffix := upper[close+1:]
	if suffix == "" {
		return "BODY[]", 0, true
	}
	if !strings.HasPrefix(suffix, "<") || !strings.HasSuffix(suffix, ">") {
		return "", 0, false
	}
	from, err := strconv.Atoi(strings.SplitN(suffix[1:len(suffix)-1], ".", 2)[0])
	if err != nil || from < 0 {
		return "", 0, false
	}
	return "BODY[]<" + strconv.Itoa(from) + ">", from, true
}
func loopbackFetchItemsSupported(items []string) bool {
	for index, item := range items {
		switch strings.ToUpper(item) {
		case "ENVELOPE", "FLAGS", "UID", "INTERNALDATE", "RFC822.SIZE", "BODYSTRUCTURE":
			continue
		}
		if _, _, body := loopbackBodySection(item); !body || index != len(items)-1 {
			return false
		}
	}
	return len(items) > 0
}
func loopbackSequenceNumbers(specification string, highest uint32) ([]uint32, bool) {
	numbers := make([]uint32, 0, 4)
	for _, part := range strings.Split(specification, ",") {
		from, to, _ := strings.Cut(part, ":")
		if to == "" {
			to = from
		}
		first, ok := loopbackSequenceValue(from, highest)
		last, lastOK := loopbackSequenceValue(to, highest)
		if !ok || !lastOK || first > last {
			return nil, false
		}
		for number := first; number <= last; number++ {
			numbers = append(numbers, number)
		}
	}
	return numbers, len(numbers) > 0
}
func loopbackSequenceValue(token string, highest uint32) (uint32, bool) {
	if token == "*" {
		return highest, true
	}
	number, err := strconv.ParseUint(token, 10, 32)
	if err != nil || number < 1 || number > uint64(highest) {
		return 0, false
	}
	return uint32(number), true
}

// loopbackTokenize lives in imap_fake_ext_test.go; the CREATE/UID MOVE extension
// owns it because quoted mailbox names are part of those commands.
func (s *loopbackIMAPServer) commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.observed...)
}
func (s *loopbackIMAPServer) loginAttempts() []loopbackLoginAttempt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]loopbackLoginAttempt(nil), s.logins...)
}
func (s *loopbackIMAPServer) sawPlaintextTLSHello() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.plaintext
}
