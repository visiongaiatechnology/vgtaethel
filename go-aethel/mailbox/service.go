package mailbox

import (
	"crypto/tls"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"go-aethel/security"
)

var SharedService *Service

type Config struct {
	Enabled      bool   `json:"enabled"`
	Email        string `json:"email"`
	DisplayName  string `json:"display_name,omitempty"`
	Username     string `json:"username"`
	IMAPHost     string `json:"imap_host"`
	IMAPPort     int    `json:"imap_port"`
	SMTPHost     string `json:"smtp_host"`
	SMTPPort     int    `json:"smtp_port"`
	SMTPSecurity string `json:"smtp_security"` // tls or starttls
}

type Message struct {
	UID       uint32    `json:"uid"`
	Folder    string    `json:"folder"`
	From      string    `json:"from"`
	Subject   string    `json:"subject"`
	Date      time.Time `json:"date"`
	Preview   string    `json:"preview"`
	Unread    bool      `json:"unread"`
	SpamScore int       `json:"spam_score"`
	SpamClass string    `json:"spam_class"`
	// MessageID and InReplyTo come from the IMAP envelope. They are the only reliable thread
	// evidence this backend has; grouping by subject would invent conversations.
	MessageID string `json:"message_id,omitempty"`
	InReplyTo string `json:"in_reply_to,omitempty"`
}

type Folder struct {
	Name       string   `json:"name"`
	Delimiter  string   `json:"delimiter"`
	Attributes []string `json:"attributes,omitempty"`
}

type OutgoingMessage struct {
	To      []string `json:"to"`
	CC      []string `json:"cc,omitempty"`
	Subject string   `json:"subject"`
	Body    string   `json:"body"`
}

type Service struct {
	configPath string
	vault      *security.SecretVault
	store      *SecureMailStore
	storeErr   error
}

func NewService(configPath string, vault *security.SecretVault) *Service {
	directory := filepath.Dir(configPath)
	store := NewSecureMailStore(filepath.Join(directory, "mail_store.enc"), filepath.Join(directory, "mail_mldsa65_key.enc"))
	storeErr := store.Load()
	return &Service{configPath: configPath, vault: vault, store: store, storeErr: storeErr}
}

func tlsConfig(host string) *tls.Config {
	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
}

func hasHeaderBreak(value string) bool { return strings.ContainsAny(value, "\r\n") }

func boundedText(value string, limit int) string {
	value = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, value))
	runes := []rune(value)
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return value
}
