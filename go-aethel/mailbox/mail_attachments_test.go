package mailbox

// The mail attachment boundary is fully sender-controlled MIME. These tests pin the parser
// (names, sizes, caps, oversized handling, malformed structure) without a network; the IMAP
// fetch itself stays NOT_TESTED (no account in this environment).

import (
	"errors"
	"strings"
	"testing"
)

// buildMailWithAttachments assembles a multipart message with one text part and the given
// attachments (filename, body).
func buildMailWithAttachments(attachments ...[2]string) string {
	var builder strings.Builder
	builder.WriteString("From: sender@example.test\r\nSubject: Belege\r\nContent-Type: multipart/mixed; boundary=\"b\"\r\n\r\n")
	builder.WriteString("--b\r\nContent-Type: text/plain\r\n\r\nHallo\r\n")
	for _, attachment := range attachments {
		filename := attachment[0]
		builder.WriteString("--b\r\n")
		builder.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
		builder.WriteString("Content-Disposition: attachment; filename=\"" + filename + "\"\r\n\r\n")
		builder.WriteString(attachment[1])
		builder.WriteString("\r\n")
	}
	builder.WriteString("--b--\r\n")
	return builder.String()
}

func TestParseMailAttachmentPartsMetadataAndBytes(t *testing.T) {
	raw := buildMailWithAttachments(
		[2]string{"befund.txt", "Befundinhalt"},
		[2]string{"evidenz.csv", "a,b\n1,2"},
	)
	parts, err := parseMailAttachmentParts([]byte(raw))
	if err != nil {
		t.Fatalf("parseMailAttachmentParts: %v", err)
	}
	if len(parts) != 2 {
		t.Fatalf("parsed %d attachments, want 2", len(parts))
	}
	if parts[0].Index != 0 || parts[0].FileName != "befund.txt" || string(parts[0].Data) != "Befundinhalt" {
		t.Fatalf("first attachment is wrong: %+v data=%q", parts[0].MailAttachment, parts[0].Data)
	}
	if parts[0].ContentType != "text/plain" {
		t.Fatalf("content type was not normalized: %q", parts[0].ContentType)
	}
	if parts[0].SizeBytes != int64(len("Befundinhalt")) || parts[0].TooLarge {
		t.Fatalf("size/too-large flag are wrong: %+v", parts[0].MailAttachment)
	}
	if parts[1].Index != 1 || parts[1].FileName != "evidenz.csv" {
		t.Fatalf("second attachment is wrong: %+v", parts[1].MailAttachment)
	}
}

func TestParseMailAttachmentPartsWithoutAttachments(t *testing.T) {
	raw := "From: a@example.test\r\nSubject: Text\r\nContent-Type: text/plain\r\n\r\nNur Text\r\n"
	parts, err := parseMailAttachmentParts([]byte(raw))
	if err != nil {
		t.Fatalf("parse a plain message: %v", err)
	}
	if len(parts) != 0 {
		t.Fatalf("plain message exposed %d attachments", len(parts))
	}
}

func TestParseMailAttachmentPartsBoundsTheList(t *testing.T) {
	attachments := make([][2]string, 0, MaxMailAttachments+2)
	for index := 0; index < MaxMailAttachments+2; index++ {
		attachments = append(attachments, [2]string{"datei-" + strings.Repeat("a", index%3+1) + ".txt", "x"})
	}
	parts, err := parseMailAttachmentParts([]byte(buildMailWithAttachments(attachments...)))
	if err != nil {
		t.Fatalf("parse bounded attachments: %v", err)
	}
	if len(parts) != MaxMailAttachments {
		t.Fatalf("listed %d attachments, cap is %d", len(parts), MaxMailAttachments)
	}
	for position, part := range parts {
		if part.Index != position {
			t.Fatalf("attachment %d has index %d", position, part.Index)
		}
	}
}

func TestParseMailAttachmentPartsMarksOversized(t *testing.T) {
	big := strings.Repeat("x", MaxMailAttachmentBytes+1)
	parts, err := parseMailAttachmentParts([]byte(buildMailWithAttachments([2]string{"gross.bin", big})))
	if err != nil {
		t.Fatalf("parse oversized attachment: %v", err)
	}
	if len(parts) != 1 || !parts[0].TooLarge {
		t.Fatalf("oversized attachment was not marked: %+v", parts)
	}
	if parts[0].Data != nil {
		t.Fatal("oversized attachment kept its bytes in memory")
	}
	if parts[0].SizeBytes <= MaxMailAttachmentBytes {
		t.Fatalf("oversized attachment size = %d", parts[0].SizeBytes)
	}
}

func TestParseMailAttachmentPartsRejectsBrokenMIME(t *testing.T) {
	if _, err := parseMailAttachmentParts([]byte("\x00\x01\x02 not mime")); err == nil {
		t.Fatal("broken MIME structure was accepted")
	}
}

func TestMailAttachmentServiceValidation(t *testing.T) {
	service := &Service{}
	if _, err := service.GetMessageAttachments("bad/folder", 0); err == nil {
		t.Fatal("invalid folder/uid was accepted")
	}
	if _, err := service.ImportMessageAttachment("INBOX", 0, -1); err == nil {
		t.Fatal("negative attachment index was accepted")
	}
}

func TestMailAttachmentSentinelErrors(t *testing.T) {
	if !errors.Is(ErrMailAttachmentNotFound, ErrMailAttachmentNotFound) {
		t.Fatal("sentinel comparison is broken")
	}
	if !strings.Contains(ErrMailAttachmentTooLarge.Error(), "limit") {
		t.Fatalf("too-large error is not descriptive: %v", ErrMailAttachmentTooLarge)
	}
}
