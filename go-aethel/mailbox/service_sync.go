package mailbox

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-imap"
	imapclient "github.com/emersion/go-imap/client"
	messageMail "github.com/emersion/go-message/mail"
	"go-aethel/security"
)

// imapDialTLS is the single TLS dial indirection. Production keeps the verified
// DialWithDialerTLS path; an integration test can inject a dialer that trusts a generated test
// CA, which is the only way to drive the real Service over loopback without trusting a foreign
// certificate in the host store or disabling verification.
var imapDialTLS = func(dialer *net.Dialer, address string, config *tls.Config) (*imapclient.Client, error) {
	return imapclient.DialWithDialerTLS(dialer, address, config)
}

func (s *Service) ListMessages(limit int) ([]Message, error) {
	return s.ListFolderMessages("INBOX", limit)
}

func (s *Service) ListFolderMessages(folder string, limit int) ([]Message, error) {
	if s.storeErr != nil {
		return nil, errors.New("encrypted mail archive integrity check failed")
	}
	cfg, password, err := s.credentials()
	if err != nil {
		return nil, err
	}
	if limit < 1 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	dialer := &net.Dialer{Timeout: 12 * time.Second, KeepAlive: 20 * time.Second}
	client, err := imapDialTLS(dialer, net.JoinHostPort(cfg.IMAPHost, fmt.Sprint(cfg.IMAPPort)), tlsConfig(cfg.IMAPHost))
	if err != nil {
		return nil, errors.New("secure IMAP connection failed")
	}
	client.Timeout = 20 * time.Second
	defer client.Logout()
	if err := client.Login(cfg.Username, password); err != nil {
		return nil, errors.New("IMAP authentication failed")
	}
	if !validMailboxName(folder) {
		return nil, errors.New("mail folder is invalid")
	}
	selected, err := client.Select(folder, true)
	if err != nil {
		return nil, errors.New("IMAP inbox selection failed")
	}
	if selected.Messages == 0 {
		return []Message{}, nil
	}
	start := uint32(1)
	if selected.Messages > uint32(limit) {
		start = selected.Messages - uint32(limit) + 1
	}
	set := new(imap.SeqSet)
	set.AddRange(start, selected.Messages)
	section := &imap.BodySectionName{Peek: true, Partial: []int{0, 128 << 10}}
	items := []imap.FetchItem{imap.FetchEnvelope, imap.FetchFlags, imap.FetchUid, section.FetchItem()}
	channel := make(chan *imap.Message, limit)
	fetchErr := make(chan error, 1)
	// The reader below waits for this channel, so a contained panic must still
	// publish a result instead of turning a crash into a deadlock.
	go func() {
		var fetchFault error
		if fault := security.CaptureBackgroundFault("mailbox.fetch", func() {
			fetchFault = client.Fetch(set, items, channel)
		}); fault != nil {
			fetchFault = fault
		}
		fetchErr <- fetchFault
	}()
	messages := make([]Message, 0, limit)
	for item := range channel {
		if item == nil || item.Envelope == nil {
			continue
		}
		preview := ""
		if body := item.GetBody(section); body != nil {
			preview = extractPreview(body)
		}
		from := ""
		if len(item.Envelope.From) > 0 {
			from = item.Envelope.From[0].Address()
			if item.Envelope.From[0].PersonalName != "" {
				from = item.Envelope.From[0].PersonalName + " <" + from + ">"
			}
		}
		stored := StoredMessage{AccountID: strings.ToLower(cfg.Email), Folder: folder, UID: item.Uid, From: boundedText(from, 500), Subject: boundedText(item.Envelope.Subject, 1000), Date: item.Envelope.Date.UTC(), TextBody: preview, Unread: !containsFlag(item.Flags, imap.SeenFlag)}
		assessment := AssessSpam(stored)
		stored.SpamScore, stored.SpamClass, stored.SpamReasons = assessment.Score, assessment.Class, assessment.Reasons
		if err := s.store.UpsertMessages([]StoredMessage{stored}); err != nil {
			return nil, errors.New("encrypted mail archive write failed")
		}
		messages = append(messages, Message{
			UID: item.Uid, Folder: folder, From: stored.From, Subject: stored.Subject,
			Date: stored.Date, Preview: preview, Unread: stored.Unread, SpamScore: assessment.Score, SpamClass: assessment.Class,
			MessageID: boundedText(item.Envelope.MessageId, 500), InReplyTo: boundedText(item.Envelope.InReplyTo, 500),
		})
	}
	if err := <-fetchErr; err != nil {
		return nil, errors.New("IMAP message fetch failed")
	}
	sort.Slice(messages, func(i, j int) bool { return messages[i].Date.After(messages[j].Date) })
	return messages, nil
}

func (s *Service) ListFolders() ([]Folder, error) {
	cfg, password, err := s.credentials()
	if err != nil {
		return nil, err
	}
	client, err := dialIMAP(cfg, password)
	if err != nil {
		return nil, err
	}
	defer client.Logout()
	channel := make(chan *imap.MailboxInfo, 64)
	errCh := make(chan error, 1)
	go func() {
		var listFault error
		if fault := security.CaptureBackgroundFault("mailbox.list_folders", func() {
			listFault = client.List("", "*", channel)
		}); fault != nil {
			listFault = fault
		}
		errCh <- listFault
	}()
	folders := make([]Folder, 0, 16)
	for info := range channel {
		if info != nil {
			folders = append(folders, Folder{Name: info.Name, Delimiter: info.Delimiter, Attributes: info.Attributes})
		}
	}
	if err := <-errCh; err != nil {
		return nil, errors.New("IMAP folder listing failed")
	}
	sort.Slice(folders, func(i, j int) bool { return strings.ToLower(folders[i].Name) < strings.ToLower(folders[j].Name) })
	return folders, nil
}

func (s *Service) CreateFolder(name string) error {
	if !validMailboxName(name) || strings.EqualFold(name, "INBOX") {
		return errors.New("mail folder is invalid")
	}
	cfg, password, err := s.credentials()
	if err != nil {
		return err
	}
	client, err := dialIMAP(cfg, password)
	if err != nil {
		return err
	}
	defer client.Logout()
	if err := client.Create(name); err != nil {
		return errors.New("IMAP folder creation failed")
	}
	return nil
}

func (s *Service) MoveMessage(folder string, uid uint32, destination string) error {
	if !validMailboxName(folder) || !validMailboxName(destination) || uid == 0 {
		return errors.New("mail move request is invalid")
	}
	cfg, password, err := s.credentials()
	if err != nil {
		return err
	}
	client, err := dialIMAP(cfg, password)
	if err != nil {
		return err
	}
	defer client.Logout()
	if _, err := client.Select(folder, false); err != nil {
		return errors.New("IMAP folder selection failed")
	}
	set := new(imap.SeqSet)
	set.AddNum(uid)
	if err := client.UidMove(set, destination); err != nil {
		return errors.New("IMAP message move failed")
	}
	return nil
}

func dialIMAP(cfg Config, password string) (*imapclient.Client, error) {
	dialer := &net.Dialer{Timeout: 12 * time.Second, KeepAlive: 20 * time.Second}
	client, err := imapDialTLS(dialer, net.JoinHostPort(cfg.IMAPHost, fmt.Sprint(cfg.IMAPPort)), tlsConfig(cfg.IMAPHost))
	if err != nil {
		return nil, errors.New("secure IMAP connection failed")
	}
	client.Timeout = 20 * time.Second
	if err := client.Login(cfg.Username, password); err != nil {
		client.Logout()
		return nil, errors.New("IMAP authentication failed")
	}
	return client, nil
}

func validMailboxName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 240 || strings.ContainsAny(name, "\x00\r\n") {
		return false
	}
	return true
}

func (s *Service) TestConnection() error {
	_, err := s.ListMessages(1)
	return err
}

func extractPreview(reader io.Reader) string {
	message, err := messageMail.CreateReader(reader)
	if err != nil {
		return ""
	}
	defer message.Close()
	for {
		part, err := message.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			break
		}
		inline, ok := part.Header.(*messageMail.InlineHeader)
		if !ok {
			continue
		}
		contentType, _, _ := inline.ContentType()
		if contentType != "text/plain" {
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(part.Body, 8192))
		return boundedText(string(data), 1200)
	}
	return ""
}

func containsFlag(flags []string, target string) bool {
	for _, flag := range flags {
		if flag == target {
			return true
		}
	}
	return false
}
