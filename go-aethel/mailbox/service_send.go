package mailbox

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	messageMail "github.com/emersion/go-message/mail"
)

// smtpTLSConfig is the single TLS configuration indirection for SMTP, the sibling of
// imapDialTLS. Production returns the verified tlsConfig unchanged (system roots only,
// ServerName set, TLS 1.2 minimum, no InsecureSkipVerify). The SMTP loopback integration
// test replaces it for the duration of a test with the same production configuration plus
// a CA generated inside the test; that is the only way to drive openSMTP's real implicit
// TLS and STARTTLS handshakes over 127.0.0.1 without installing a foreign root into the
// host trust store or disabling certificate verification.
var smtpTLSConfig = tlsConfig

func (s *Service) Send(message OutgoingMessage) error {
	cfg, password, err := s.credentials()
	if err != nil {
		return err
	}
	to, err := validateAddressList(message.To, 20)
	if err != nil || len(to) == 0 {
		return errors.New("recipient list is invalid")
	}
	cc, err := validateAddressList(message.CC, 20)
	if err != nil {
		return errors.New("CC list is invalid")
	}
	if hasHeaderBreak(message.Subject) {
		return errors.New("mail subject contains a forbidden header break")
	}
	message.Subject = boundedText(message.Subject, 500)
	message.Body = boundedText(message.Body, 200000)
	if message.Subject == "" || message.Body == "" {
		return errors.New("mail subject and body are required")
	}
	payload, err := buildMessage(cfg, to, cc, message.Subject, message.Body)
	if err != nil {
		return errors.New("mail message could not be encoded")
	}
	address := net.JoinHostPort(cfg.SMTPHost, fmt.Sprint(cfg.SMTPPort))
	client, err := openSMTP(address, cfg)
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.Auth(smtp.PlainAuth("", cfg.Username, password, cfg.SMTPHost)); err != nil {
		return errors.New("SMTP authentication failed")
	}
	if err := client.Mail(cfg.Email); err != nil {
		return errors.New("SMTP sender rejected")
	}
	for _, recipient := range append(append([]string(nil), to...), cc...) {
		if err := client.Rcpt(recipient); err != nil {
			return errors.New("SMTP recipient rejected")
		}
	}
	writer, err := client.Data()
	if err != nil {
		return errors.New("SMTP DATA command rejected")
	}
	if _, err := writer.Write(payload); err != nil {
		writer.Close()
		return errors.New("SMTP message transfer failed")
	}
	if err := writer.Close(); err != nil {
		return errors.New("SMTP message finalization failed")
	}
	if err := client.Quit(); err != nil {
		return errors.New("SMTP server did not confirm completion")
	}
	return nil
}

func openSMTP(address string, cfg Config) (*smtp.Client, error) {
	dialer := &net.Dialer{Timeout: 12 * time.Second, KeepAlive: 20 * time.Second}
	if cfg.SMTPSecurity == "tls" {
		connection, err := tls.DialWithDialer(dialer, "tcp", address, smtpTLSConfig(cfg.SMTPHost))
		if err != nil {
			return nil, errors.New("secure SMTP connection failed")
		}
		_ = connection.SetDeadline(time.Now().Add(30 * time.Second))
		client, err := smtp.NewClient(connection, cfg.SMTPHost)
		if err != nil {
			connection.Close()
			return nil, errors.New("SMTP session initialization failed")
		}
		return client, nil
	}
	connection, err := dialer.Dial("tcp", address)
	if err != nil {
		return nil, errors.New("SMTP connection failed")
	}
	_ = connection.SetDeadline(time.Now().Add(30 * time.Second))
	client, err := smtp.NewClient(connection, cfg.SMTPHost)
	if err != nil {
		connection.Close()
		return nil, errors.New("SMTP session initialization failed")
	}
	if ok, _ := client.Extension("STARTTLS"); !ok {
		client.Close()
		return nil, errors.New("SMTP server does not offer STARTTLS")
	}
	if err := client.StartTLS(smtpTLSConfig(cfg.SMTPHost)); err != nil {
		client.Close()
		return nil, errors.New("SMTP STARTTLS negotiation failed")
	}
	return client, nil
}

func buildMessage(cfg Config, to, cc []string, subject, body string) ([]byte, error) {
	var output bytes.Buffer
	header := messageMail.Header{}
	from := &mail.Address{Name: cfg.DisplayName, Address: cfg.Email}
	header.SetAddressList("From", []*mail.Address{from})
	header.SetAddressList("To", parsedAddresses(to))
	if len(cc) > 0 {
		header.SetAddressList("Cc", parsedAddresses(cc))
	}
	header.SetSubject(subject)
	header.SetDate(time.Now().UTC())
	header.GenerateMessageID()
	writer, err := messageMail.CreateWriter(&output, header)
	if err != nil {
		return nil, err
	}
	inline := messageMail.InlineHeader{}
	inline.Set("Content-Type", "text/plain; charset=utf-8")
	part, err := writer.CreateSingleInline(inline)
	if err != nil {
		writer.Close()
		return nil, err
	}
	if _, err := io.WriteString(part, body); err != nil {
		part.Close()
		writer.Close()
		return nil, err
	}
	if err := part.Close(); err != nil {
		writer.Close()
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func validateAddressList(values []string, max int) ([]string, error) {
	if len(values) > max {
		return nil, errors.New("recipient limit exceeded")
	}
	result := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		if hasHeaderBreak(value) {
			return nil, errors.New("invalid recipient")
		}
		parsed, err := mail.ParseAddress(strings.TrimSpace(value))
		if err != nil || parsed.Address == "" {
			return nil, errors.New("invalid recipient")
		}
		canonical := strings.ToLower(parsed.Address)
		if !seen[canonical] {
			seen[canonical] = true
			result = append(result, parsed.Address)
		}
	}
	return result, nil
}

func parsedAddresses(values []string) []*mail.Address {
	result := make([]*mail.Address, 0, len(values))
	for _, value := range values {
		result = append(result, &mail.Address{Address: value})
	}
	return result
}
