package mailbox

// SMTP wire assertions used by smtp_loopback_test.go: the envelope commands recorded
// by the fake server and the MIME message parsed from the raw DATA payload.
import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

var smtpLoopbackMessageIDPattern = regexp.MustCompile(`^<[^<>@\s]+\.[^<>@\s]+@[^<>@\s]+>$`)

// assertLoopbackSMTPEnvelope checks the exact MAIL/RCPT commands and the recorded
// SMTP envelope against the outgoing message.
func assertLoopbackSMTPEnvelope(t *testing.T, server *smtpLoopbackServer, outgoing OutgoingMessage) {
	t.Helper()
	wantRecipients := append(append([]string(nil), outgoing.To...), outgoing.CC...)
	envelope := server.envelopeSnapshot()
	if envelope.from != "operator@example.com" {
		t.Fatalf("mailbox: SMTP envelope sender %q, want %q", envelope.from, "operator@example.com")
	}
	if !slices.Equal(envelope.recipients, wantRecipients) {
		t.Fatalf("mailbox: SMTP envelope recipients %v, want To-then-CC %v", envelope.recipients, wantRecipients)
	}
	if len(envelope.rejected) != 0 {
		t.Fatalf("mailbox: the fake SMTP server rejected recipients %v on the positive path", envelope.rejected)
	}
	if len(envelope.data) == 0 {
		t.Fatal("mailbox: the fake SMTP server received no DATA payload")
	}
	if transfers := server.transferCount(); transfers != 1 {
		t.Fatalf("mailbox: the fake SMTP server completed %d transfers, want 1", transfers)
	}
	commands := server.commandLines()
	if len(commands) < 4 {
		t.Fatalf("mailbox: the fake SMTP server saw only %d commands: %v", len(commands), commands)
	}
	mailIndex := -1
	for index, command := range commands {
		if strings.HasPrefix(command, "MAIL FROM:") {
			mailIndex = index
			if command != "MAIL FROM:<operator@example.com>" {
				t.Fatalf("mailbox: MAIL command %q, want %q", command, "MAIL FROM:<operator@example.com>")
			}
		}
	}
	if mailIndex < 0 {
		t.Fatalf("mailbox: the fake SMTP server saw no MAIL command: %v", commands)
	}
	gotRecipients := make([]string, 0, len(wantRecipients))
	for _, command := range commands[mailIndex+1:] {
		if !strings.HasPrefix(command, "RCPT TO:") {
			continue
		}
		gotRecipients = append(gotRecipients, strings.TrimSuffix(strings.TrimPrefix(command, "RCPT TO:<"), ">"))
	}
	if !slices.Equal(gotRecipients, wantRecipients) {
		t.Fatalf("mailbox: RCPT commands carried %v, want To-then-CC %v", gotRecipients, wantRecipients)
	}
	if commands[len(commands)-1] != "QUIT" {
		t.Fatalf("mailbox: the SMTP session did not end with QUIT, last command %q", commands[len(commands)-1])
	}
}

// assertLoopbackOutgoingMessage parses the raw DATA payload and verifies the full
// MIME structure and the submitted body. data came off the wire, not from
// buildMessage's return value.
func assertLoopbackOutgoingMessage(t *testing.T, data []byte, outgoing OutgoingMessage) {
	t.Helper()
	for _, line := range strings.Split(string(data), "\n") {
		if line != "" && !strings.HasSuffix(line, "\r") {
			t.Fatalf("mailbox: SMTP DATA contains a bare LF line %q; SMTP requires CRLF", line)
		}
	}
	message, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("mailbox: the DATA payload does not parse as an RFC 5322 message: %v", err)
	}
	headerEnd := bytes.Index(data, []byte("\r\n\r\n"))
	if headerEnd < 0 {
		t.Fatal("mailbox: the DATA payload has no header/body separator")
	}
	if got := smtpLoopbackHeaderNames(data[:headerEnd]); !slices.Equal(got, []string{
		"cc", "content-type", "date", "from", "message-id", "mime-version", "subject", "to",
	}) {
		t.Fatalf("mailbox: the message carries headers %v, want exactly the production buildMessage set", got)
	}

	from, err := mail.ParseAddress(message.Header.Get("From"))
	if err != nil || from.Name != "Operator" || from.Address != "operator@example.com" {
		t.Fatalf("mailbox: From header %q parsed to %+v (err %v), want Operator <operator@example.com>", message.Header.Get("From"), from, err)
	}
	to, err := mail.ParseAddressList(message.Header.Get("To"))
	if err != nil {
		t.Fatalf("mailbox: To header %q is not a valid address list: %v", message.Header.Get("To"), err)
	}
	toAddresses := make([]string, 0, len(to))
	for _, address := range to {
		toAddresses = append(toAddresses, address.Address)
	}
	if !slices.Equal(toAddresses, outgoing.To) {
		t.Fatalf("mailbox: To header carries %v, want %v", toAddresses, outgoing.To)
	}
	cc, err := mail.ParseAddressList(message.Header.Get("Cc"))
	if err != nil {
		t.Fatalf("mailbox: Cc header %q is not a valid address list: %v", message.Header.Get("Cc"), err)
	}
	ccAddresses := make([]string, 0, len(cc))
	for _, address := range cc {
		ccAddresses = append(ccAddresses, address.Address)
	}
	if !slices.Equal(ccAddresses, outgoing.CC) {
		t.Fatalf("mailbox: Cc header carries %v, want %v", ccAddresses, outgoing.CC)
	}
	if message.Header.Get("Bcc") != "" {
		t.Fatalf("mailbox: the message leaked a Bcc header %q", message.Header.Get("Bcc"))
	}
	if subject := message.Header.Get("Subject"); subject != outgoing.Subject {
		t.Fatalf("mailbox: Subject header %q, want %q", subject, outgoing.Subject)
	}
	date, err := mail.ParseDate(message.Header.Get("Date"))
	if err != nil {
		t.Fatalf("mailbox: Date header %q does not parse: %v", message.Header.Get("Date"), err)
	}
	if skew := time.Since(date); skew < -2*time.Minute || skew > 2*time.Minute {
		t.Fatalf("mailbox: Date header %s is not the send time (skew %s)", date.UTC(), skew)
	}
	if messageID := message.Header.Get("Message-ID"); !smtpLoopbackMessageIDPattern.MatchString(messageID) {
		t.Fatalf("mailbox: Message-ID %q does not match the generated RFC 2822 form", messageID)
	}
	if version := message.Header.Get("MIME-Version"); version != "1.0" {
		t.Fatalf("mailbox: MIME-Version %q, want 1.0", version)
	}

	mediaType, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/mixed" || params["boundary"] == "" {
		t.Fatalf("mailbox: Content-Type %q parsed to %q %v, want multipart/mixed with a boundary", message.Header.Get("Content-Type"), mediaType, params)
	}
	partReader := multipart.NewReader(message.Body, params["boundary"])
	// NextRawPart keeps Content-Transfer-Encoding; NextPart would decode it in Go
	// 1.26 and delete the header, which would hide the production encoding from the
	// assertion.
	part, err := partReader.NextRawPart()
	if err != nil {
		t.Fatalf("mailbox: the message has no inline text part: %v", err)
	}
	partType, _, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
	if err != nil || partType != "text/plain" {
		t.Fatalf("mailbox: inline part Content-Type %q parsed to %q, want text/plain", part.Header.Get("Content-Type"), partType)
	}
	if encoding := part.Header.Get("Content-Transfer-Encoding"); encoding != "quoted-printable" {
		t.Fatalf("mailbox: inline part Content-Transfer-Encoding %q, want quoted-printable", encoding)
	}
	disposition, _, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	if err != nil || disposition != "inline" {
		t.Fatalf("mailbox: inline part Content-Disposition %q parsed to %q, want inline", part.Header.Get("Content-Disposition"), disposition)
	}
	decoded, err := io.ReadAll(quotedprintable.NewReader(part))
	if err != nil {
		t.Fatalf("mailbox: cannot decode the quoted-printable body: %v", err)
	}
	if got, want := normalizeLoopbackLineEndings(string(decoded)), normalizeLoopbackLineEndings(outgoing.Body); got != want {
		t.Fatalf("mailbox: body on the wire %q, want %q", got, want)
	}
	if _, err := partReader.NextRawPart(); err != io.EOF {
		t.Fatalf("mailbox: the message carries more than one inline part (next part error %v)", err)
	}
}

// smtpLoopbackHeaderNames returns the sorted lower-case header field names of a raw
// header block, skipping folded continuation lines.
func smtpLoopbackHeaderNames(headerBlock []byte) []string {
	names := make([]string, 0, 8)
	for _, line := range strings.Split(string(headerBlock), "\r\n") {
		if line == "" || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		name, _, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		names = append(names, strings.ToLower(strings.TrimSpace(name)))
	}
	slices.Sort(names)
	return names
}

func normalizeLoopbackLineEndings(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	return strings.ReplaceAll(value, "\r", "\n")
}
