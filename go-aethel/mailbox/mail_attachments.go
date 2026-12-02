// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/mailbox/mail_attachments.go
// Purpose: Read attachment metadata from a mail and import one attachment into Sphere (SPH-173).
//
// The reading pane already shows the message body. This module adds the missing product step:
// the operator can see what a mail carries and import one attachment into a Sphere object
// through the existing content-addressed attachment engine — no binary travels through JSON.
//
// Limits are deliberate and shared with the engine: at most MaxMailAttachments listed, and an
// attachment larger than MaxMailAttachmentBytes is marked TooLarge and can never be imported.
// Nothing here is stored in the sealed mail archive; the bytes are read on demand.

package mailbox

import (
	"bytes"
	"errors"
	"io"
	"strings"

	messageMail "github.com/emersion/go-message/mail"
)

const (
	// MaxMailAttachmentBytes bounds one importable attachment. It matches the Sphere
	// attachment cap so an imported mail attachment can always be stored.
	MaxMailAttachmentBytes = 16 << 20
	// MaxMailAttachments bounds how many attachments one message may expose.
	MaxMailAttachments = 10
	// maxMailRawRead bounds the whole MIME message read for attachment operations. One 16 MiB
	// attachment plus MIME overhead must fit.
	maxMailRawRead = MaxMailAttachmentBytes + 8<<20
	// maxMailContentTypeRunes keeps the media type metadata-sized.
	maxMailContentTypeRunes = 120
)

// Sentinel errors let the HTTP layer distinguish a caller problem (400) from a mailbox
// problem (502) without string matching.
var (
	ErrMailAttachmentNotFound = errors.New("mail attachment not found")
	ErrMailAttachmentTooLarge = errors.New("mail attachment exceeds the import limit")
	ErrMailAttachmentEmpty    = errors.New("mail attachment is empty")
)

// MailAttachment is one attachment's metadata. Index is its position in the message's
// attachment list and is the handle used for import.
type MailAttachment struct {
	Index       int    `json:"index"`
	FileName    string `json:"file_name"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	TooLarge    bool   `json:"too_large,omitempty"`
}

// MailAttachmentPart is metadata plus bytes for one attachment. Data is never serialized.
type MailAttachmentPart struct {
	MailAttachment
	Data []byte `json:"-"`
}

func sanitizeMailContentType(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if index := strings.IndexByte(value, ';'); index >= 0 {
		value = strings.TrimSpace(value[:index])
	}
	if value == "" {
		return "application/octet-stream"
	}
	if len([]rune(value)) > maxMailContentTypeRunes {
		return "application/octet-stream"
	}
	return value
}

// parseMailAttachmentParts walks the MIME structure and returns metadata plus bytes for up to
// MaxMailAttachments attachments. Attachments beyond the cap are omitted (documented); an
// oversized one is still listed with TooLarge so the UI can say why it cannot be imported.
func parseMailAttachmentParts(raw []byte) ([]MailAttachmentPart, error) {
	reader, err := messageMail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("mail MIME structure is invalid")
	}
	defer reader.Close()

	parts := make([]MailAttachmentPart, 0)
	index := 0
	for {
		part, partErr := reader.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil {
			return nil, errors.New("mail MIME part could not be decoded")
		}
		attachment, ok := part.Header.(*messageMail.AttachmentHeader)
		if !ok {
			continue
		}
		currentIndex := index
		index++
		if len(parts) >= MaxMailAttachments {
			continue
		}
		filename, _ := attachment.Filename()
		contentType, _, _ := attachment.ContentType()
		data, readErr := io.ReadAll(io.LimitReader(part.Body, MaxMailAttachmentBytes+1))
		if readErr != nil {
			return nil, errors.New("mail attachment could not be read")
		}
		entry := MailAttachmentPart{MailAttachment: MailAttachment{
			Index:       currentIndex,
			FileName:    boundedText(filename, 160),
			ContentType: sanitizeMailContentType(contentType),
			SizeBytes:   int64(len(data)),
		}}
		if len(data) > MaxMailAttachmentBytes {
			entry.TooLarge = true
		} else {
			entry.Data = data
		}
		parts = append(parts, entry)
	}
	return parts, nil
}

// GetMessageAttachments lists the attachments of one message (metadata only).
func (s *Service) GetMessageAttachments(folder string, uid uint32) ([]MailAttachment, error) {
	if s.storeErr != nil {
		return nil, errors.New("encrypted mail archive integrity check failed")
	}
	if !validMailboxName(folder) || uid == 0 {
		return nil, errors.New("mail message request is invalid")
	}
	_, _, raw, err := s.fetchUIDBody(folder, uid, maxMailRawRead)
	if err != nil {
		return nil, err
	}
	parts, err := parseMailAttachmentParts(raw)
	if err != nil {
		return nil, err
	}
	result := make([]MailAttachment, len(parts))
	for position, part := range parts {
		result[position] = part.MailAttachment
	}
	return result, nil
}

// ImportMessageAttachment returns the bytes of one attachment after re-checking its limits.
func (s *Service) ImportMessageAttachment(folder string, uid uint32, index int) (MailAttachmentPart, error) {
	if s.storeErr != nil {
		return MailAttachmentPart{}, errors.New("encrypted mail archive integrity check failed")
	}
	if !validMailboxName(folder) || uid == 0 {
		return MailAttachmentPart{}, errors.New("mail message request is invalid")
	}
	if index < 0 {
		return MailAttachmentPart{}, errors.New("mail attachment index is invalid")
	}
	_, _, raw, err := s.fetchUIDBody(folder, uid, maxMailRawRead)
	if err != nil {
		return MailAttachmentPart{}, err
	}
	parts, err := parseMailAttachmentParts(raw)
	if err != nil {
		return MailAttachmentPart{}, err
	}
	for _, part := range parts {
		if part.Index != index {
			continue
		}
		if part.TooLarge {
			return MailAttachmentPart{}, ErrMailAttachmentTooLarge
		}
		if len(part.Data) == 0 {
			return MailAttachmentPart{}, ErrMailAttachmentEmpty
		}
		return part, nil
	}
	return MailAttachmentPart{}, ErrMailAttachmentNotFound
}
