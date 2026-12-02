package mailbox

// Test-only SMTP fake: protocol helpers, response writing and the server-side
// evidence accessors used by smtp_loopback_test.go. The session state machine and
// the TLS front ends live in smtp_fake_test.go; this file exists only to keep every
// test file below the 500-line ceiling.
import (
	"bufio"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// smtpLoopbackReadData reads a dot-terminated DATA payload, undoing dot-stuffing.
func smtpLoopbackReadData(reader *bufio.Reader, connection net.Conn) ([]byte, error) {
	data := make([]byte, 0, 4096)
	for {
		_ = connection.SetReadDeadline(time.Now().Add(smtpLoopbackTimeout))
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		if line == ".\r\n" || line == ".\n" {
			return data, nil
		}
		if strings.HasPrefix(line, "..") {
			line = line[1:]
		}
		if len(data)+len(line) > smtpLoopbackMaxData {
			return nil, fmt.Errorf("DATA payload exceeds %d bytes", smtpLoopbackMaxData)
		}
		data = append(data, line...)
	}
}

func smtpLoopbackPathAddress(arguments, prefix string) (string, bool) {
	upper := strings.ToUpper(arguments)
	if !strings.HasPrefix(upper, prefix) {
		return "", false
	}
	rest := strings.TrimSpace(arguments[len(prefix):])
	open, closeIndex := strings.IndexByte(rest, '<'), strings.IndexByte(rest, '>')
	if open != 0 || closeIndex <= open {
		return "", false
	}
	address := strings.TrimSpace(rest[open+1 : closeIndex])
	if address == "" || strings.ContainsAny(address, " \t\r\n<>") {
		return "", false
	}
	return address, true
}

func smtpLoopbackRecipientAllowed(address string) bool {
	for _, allowed := range smtpLoopbackRecipients {
		if strings.EqualFold(address, allowed) {
			return true
		}
	}
	return false
}

// writeResponse writes a single response, or a multi-line reply where every line but
// the last uses the continuation separator "-".
func (s *smtpLoopbackServer) writeResponse(writer *bufio.Writer, code int, lines ...string) {
	if len(lines) == 0 {
		lines = []string{"Ok"}
	}
	for index, line := range lines {
		separator := "-"
		if index == len(lines)-1 {
			separator = " "
		}
		fmt.Fprintf(writer, "%d%s%s\r\n", code, separator, line)
	}
	_ = writer.Flush()
}

func (s *smtpLoopbackServer) recordCommand(line string) {
	s.mu.Lock()
	s.commands = append(s.commands, line)
	s.mu.Unlock()
}

func (s *smtpLoopbackServer) recordAuth(username, password string, accepted bool) {
	s.mu.Lock()
	s.auths = append(s.auths, smtpLoopbackAuthAttempt{username: username, password: password, accepted: accepted})
	s.mu.Unlock()
}

func (s *smtpLoopbackServer) recordFrom(address string) {
	s.mu.Lock()
	s.envelope.from = address
	s.mu.Unlock()
}

func (s *smtpLoopbackServer) recordRejectedRecipient(address string) {
	s.mu.Lock()
	s.envelope.rejected = append(s.envelope.rejected, address)
	s.mu.Unlock()
}

func (s *smtpLoopbackServer) recordTransfer(session *smtpLoopbackSession, data []byte) {
	s.mu.Lock()
	s.envelope.recipients = append([]string(nil), session.recipients...)
	s.envelope.data = append([]byte(nil), data...)
	s.transfers++
	s.mu.Unlock()
}

func (s *smtpLoopbackServer) recordHandshake() {
	s.mu.Lock()
	s.handshakes++
	s.mu.Unlock()
}

func (s *smtpLoopbackServer) recordStartTLS() {
	s.mu.Lock()
	s.startTLSSec++
	s.mu.Unlock()
}

func (s *smtpLoopbackServer) recordFailure(reason string) {
	s.mu.Lock()
	s.failures = append(s.failures, reason)
	s.mu.Unlock()
}

func (s *smtpLoopbackServer) commandLines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

func (s *smtpLoopbackServer) authAttempts() []smtpLoopbackAuthAttempt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]smtpLoopbackAuthAttempt(nil), s.auths...)
}

func (s *smtpLoopbackServer) envelopeSnapshot() smtpLoopbackEnvelope {
	s.mu.Lock()
	defer s.mu.Unlock()
	return smtpLoopbackEnvelope{
		from:       s.envelope.from,
		recipients: append([]string(nil), s.envelope.recipients...),
		rejected:   append([]string(nil), s.envelope.rejected...),
		data:       append([]byte(nil), s.envelope.data...),
	}
}

func (s *smtpLoopbackServer) transferCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transfers
}

func (s *smtpLoopbackServer) handshakeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.handshakes
}

func (s *smtpLoopbackServer) startTLSCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.startTLSSec
}

func (s *smtpLoopbackServer) acceptedConnections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepts
}

func (s *smtpLoopbackServer) transportFailures() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.failures...)
}

// port returns the fake SMTP server's TCP port for the Service configuration.
func (s *smtpLoopbackServer) port(t *testing.T) int {
	t.Helper()
	_, portText, err := net.SplitHostPort(s.address())
	if err != nil {
		t.Fatalf("SMTP loopback: cannot read the fake server port from %q: %v", s.address(), err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("SMTP loopback: fake server port %q is not a number: %v", portText, err)
	}
	return port
}
