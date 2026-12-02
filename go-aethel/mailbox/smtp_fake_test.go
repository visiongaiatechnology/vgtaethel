package mailbox

// Test-only minimal SMTP server for smtp_loopback_test.go.
//
// It serves exactly the surface net/smtp's Client drives through mailbox/
// service_send.go: the 220 greeting, EHLO, STARTTLS, AUTH PLAIN, MAIL, RCPT, DATA,
// RSET/NOOP and QUIT. Both production transports of openSMTP are covered:
//
//	SMTPSecurity "tls"      implicit TLS from the first byte (smtpLoopbackImplicitTLS)
//	SMTPSecurity "starttls" plaintext, mandatory STARTTLS upgrade (smtpLoopbackSTARTTLS)
//
// smtpLoopbackNoSTARTTLS is a plaintext server that does not advertise STARTTLS; the
// real client must refuse to continue instead of sending credentials in the clear.
// TLS is terminated with the in-test CA material from loopbackTLSTestCredentials; no
// certificate is installed into a host trust store.
//
// The fake is a strict state machine: commands in the wrong order, unauthenticated
// MAIL/RCPT, unknown recipients and wrong credentials get 4xx/5xx, never 2xx. Every
// command, authentication attempt, rejected recipient and the final DATA payload is
// recorded so the tests assert the real wire traffic instead of the client's claims.
import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	smtpLoopbackGreeting = "127.0.0.1 ESMTP VGT loopback fake server"
	smtpLoopbackTimeout  = 5 * time.Second
	smtpLoopbackMaxData  = 1 << 20
)

// smtpLoopbackRecipients is the fake's mailbox table. Any other RCPT is rejected
// with 550, which is how Service.Send surfaces "SMTP recipient rejected".
var smtpLoopbackRecipients = []string{
	"ada.lindqvist@example.org",
	"tomas.weber@example.net",
	"cc@example.org",
}

type smtpLoopbackMode int

const (
	smtpLoopbackImplicitTLS smtpLoopbackMode = iota
	smtpLoopbackSTARTTLS
	smtpLoopbackNoSTARTTLS
)

type smtpLoopbackAuthAttempt struct {
	username, password string
	accepted           bool
}

type smtpLoopbackEnvelope struct {
	from       string
	recipients []string
	rejected   []string
	data       []byte
}

type smtpLoopbackServer struct {
	mode     smtpLoopbackMode
	listener net.Listener
	config   *tls.Config
	username string
	password string

	mu          sync.Mutex
	connections map[net.Conn]struct{}
	commands    []string
	auths       []smtpLoopbackAuthAttempt
	envelope    smtpLoopbackEnvelope
	transfers   int
	accepts     int
	handshakes  int
	startTLSSec int
	failures    []string
	closed      bool
	wg          sync.WaitGroup
	closeOnce   sync.Once
}

// smtpLoopbackSession is per-connection transaction state; only the owning serve
// goroutine touches it.
type smtpLoopbackSession struct {
	authenticated bool
	mailFrom      string
	recipients    []string
}

func startSMTPServer(t *testing.T, mode smtpLoopbackMode, credentials *loopbackTLSCredentials) *smtpLoopbackServer {
	t.Helper()
	server := &smtpLoopbackServer{
		mode: mode, config: credentials.server, connections: map[net.Conn]struct{}{},
		username: loopbackIMAPUser, password: loopbackIMAPPassword,
	}
	var listener net.Listener
	var err error
	if mode == smtpLoopbackImplicitTLS {
		listener, err = tls.Listen("tcp", "127.0.0.1:0", credentials.server)
	} else {
		listener, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatalf("SMTP loopback: cannot listen on 127.0.0.1: %v", err)
	}
	server.listener = listener
	server.wg.Add(1)
	go server.acceptLoop()
	t.Cleanup(server.Close)
	return server
}

func (s *smtpLoopbackServer) address() string { return s.listener.Addr().String() }

// Close stops the listener, closes every accepted connection and joins every server
// goroutine, so a failed test cannot leave one behind.
func (s *smtpLoopbackServer) Close() {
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

func (s *smtpLoopbackServer) acceptLoop() {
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

func (s *smtpLoopbackServer) forgetConnection(connection net.Conn) {
	s.mu.Lock()
	delete(s.connections, connection)
	s.mu.Unlock()
	_ = connection.Close()
}

func (s *smtpLoopbackServer) serve(raw net.Conn) {
	connection := raw
	tlsActive := false
	if s.mode == smtpLoopbackImplicitTLS {
		secured, ok := raw.(*tls.Conn)
		if !ok {
			s.recordFailure("implicit TLS listener accepted a non-TLS connection")
			return
		}
		_ = secured.SetDeadline(time.Now().Add(smtpLoopbackTimeout))
		if err := secured.Handshake(); err != nil {
			s.recordFailure("implicit TLS handshake: " + err.Error())
			return
		}
		_ = secured.SetDeadline(time.Time{})
		tlsActive = true
		s.recordHandshake()
	}
	reader, writer := bufio.NewReader(connection), bufio.NewWriter(connection)
	session := &smtpLoopbackSession{}
	s.writeResponse(writer, 220, smtpLoopbackGreeting)
	for {
		_ = connection.SetReadDeadline(time.Now().Add(smtpLoopbackTimeout))
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb, arguments := line, ""
		if index := strings.IndexByte(line, ' '); index >= 0 {
			verb, arguments = line[:index], strings.TrimSpace(line[index+1:])
		}
		verb = strings.ToUpper(verb)
		s.recordCommand(line)
		switch verb {
		case "EHLO":
			extensions := []string{smtpLoopbackGreeting}
			if s.mode == smtpLoopbackSTARTTLS && !tlsActive {
				extensions = append(extensions, "STARTTLS")
			}
			extensions = append(extensions, "AUTH PLAIN")
			s.writeResponse(writer, 250, extensions...)
		case "HELO":
			s.writeResponse(writer, 250, smtpLoopbackGreeting)
		case "STARTTLS":
			stop, secured := s.handleStartTLS(writer, raw, tlsActive)
			if stop {
				return
			}
			if secured == nil {
				continue
			}
			connection = secured
			reader, writer = bufio.NewReader(connection), bufio.NewWriter(connection)
			tlsActive = true
		case "AUTH":
			s.handleAuth(writer, arguments, session, tlsActive)
		case "MAIL":
			s.handleMail(writer, arguments, session)
		case "RCPT":
			s.handleRecipient(writer, arguments, session)
		case "DATA":
			stop := s.handleData(writer, reader, connection, session)
			if stop {
				return
			}
		case "RSET":
			session.mailFrom, session.recipients = "", nil
			s.writeResponse(writer, 250, "2.0.0 Ok")
		case "NOOP":
			s.writeResponse(writer, 250, "2.0.0 Ok")
		case "QUIT":
			s.writeResponse(writer, 221, "2.0.0 Bye")
			return
		default:
			s.writeResponse(writer, 500, "5.5.2 Command unrecognized")
		}
	}
}

// handleStartTLS answers STARTTLS and upgrades the connection. stop is true when the
// session must end because the TLS handshake failed; secured is non-nil on success.
func (s *smtpLoopbackServer) handleStartTLS(writer *bufio.Writer, raw net.Conn, tlsActive bool) (stop bool, secured net.Conn) {
	if tlsActive || s.mode != smtpLoopbackSTARTTLS {
		s.writeResponse(writer, 502, "5.5.1 STARTTLS not available")
		return false, nil
	}
	s.writeResponse(writer, 220, "2.0.0 Ready to start TLS")
	tlsConnection := tls.Server(raw, s.config)
	_ = tlsConnection.SetDeadline(time.Now().Add(smtpLoopbackTimeout))
	if err := tlsConnection.Handshake(); err != nil {
		s.recordFailure("STARTTLS handshake: " + err.Error())
		return true, nil
	}
	_ = tlsConnection.SetDeadline(time.Time{})
	s.recordHandshake()
	s.recordStartTLS()
	return false, tlsConnection
}

// handleAuth decodes AUTH PLAIN and compares it with the configured credential.
// Credentials are only accepted over TLS; an AUTH before the upgrade is a protocol
// violation and records a transport failure, because the password crossed in clear.
func (s *smtpLoopbackServer) handleAuth(writer *bufio.Writer, arguments string, session *smtpLoopbackSession, tlsActive bool) {
	if s.mode == smtpLoopbackSTARTTLS && !tlsActive {
		s.recordFailure("AUTH PLAIN was received before STARTTLS")
		s.writeResponse(writer, 538, "5.7.11 Encryption required for requested authentication mechanism")
		return
	}
	fields := strings.Fields(arguments)
	if len(fields) != 2 || !strings.EqualFold(fields[0], "PLAIN") {
		s.writeResponse(writer, 504, "5.5.4 Unrecognized authentication type")
		return
	}
	decoded, err := base64.StdEncoding.DecodeString(fields[1])
	if err != nil {
		s.recordAuth("", "", false)
		s.writeResponse(writer, 501, "5.5.2 Cannot decode AUTH response")
		return
	}
	parts := strings.Split(string(decoded), "\x00")
	username, password := "", ""
	if len(parts) == 3 {
		username, password = parts[1], parts[2]
	}
	accepted := username == s.username && password == s.password
	s.recordAuth(username, password, accepted)
	if !accepted {
		s.writeResponse(writer, 535, "5.7.8 Authentication credentials invalid")
		return
	}
	session.authenticated = true
	s.writeResponse(writer, 235, "2.7.0 Authentication successful")
}

func (s *smtpLoopbackServer) handleMail(writer *bufio.Writer, arguments string, session *smtpLoopbackSession) {
	if !session.authenticated {
		s.writeResponse(writer, 530, "5.7.0 Authentication required")
		return
	}
	address, ok := smtpLoopbackPathAddress(arguments, "FROM:")
	if !ok {
		s.writeResponse(writer, 501, "5.5.4 Syntax: MAIL FROM:<address>")
		return
	}
	session.mailFrom = address
	s.recordFrom(address)
	s.writeResponse(writer, 250, "2.1.0 Sender accepted")
}

func (s *smtpLoopbackServer) handleRecipient(writer *bufio.Writer, arguments string, session *smtpLoopbackSession) {
	if session.mailFrom == "" {
		s.writeResponse(writer, 503, "5.5.1 Need MAIL before RCPT")
		return
	}
	address, ok := smtpLoopbackPathAddress(arguments, "TO:")
	if !ok {
		s.writeResponse(writer, 501, "5.5.4 Syntax: RCPT TO:<address>")
		return
	}
	if !smtpLoopbackRecipientAllowed(address) {
		s.recordRejectedRecipient(address)
		s.writeResponse(writer, 550, "5.1.1 No such user")
		return
	}
	session.recipients = append(session.recipients, address)
	s.writeResponse(writer, 250, "2.1.5 Recipient accepted")
}

// handleData reads the dot-terminated DATA payload, records the accepted envelope
// and answers 250. It returns true when the session must stop.
func (s *smtpLoopbackServer) handleData(writer *bufio.Writer, reader *bufio.Reader, connection net.Conn, session *smtpLoopbackSession) bool {
	if len(session.recipients) == 0 {
		s.writeResponse(writer, 503, "5.5.1 Need RCPT before DATA")
		return false
	}
	s.writeResponse(writer, 354, "End data with <CR><LF>.<CR><LF>")
	data, err := smtpLoopbackReadData(reader, connection)
	if err != nil {
		s.recordFailure("DATA read: " + err.Error())
		return true
	}
	s.recordTransfer(session, data)
	s.writeResponse(writer, 250, "2.0.0 Ok: queued")
	session.mailFrom, session.recipients = "", nil
	return false
}
