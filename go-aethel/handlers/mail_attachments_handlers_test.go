package handlers

// HTTP contract for mail attachments: list metadata, import one into a Sphere object. The MIME
// parsing and IMAP fetch are faked here; mailbox/mail_attachments_test.go pins the parser and
// the engine tests pin the stored blob.

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"go-aethel/mailbox"
)

type fakeMailAttachmentSource struct {
	attachments []mailbox.MailAttachment
	listErr     error
	part        mailbox.MailAttachmentPart
	importErr   error
	folder      string
	uid         uint32
	index       int
}

func (fake *fakeMailAttachmentSource) GetMessageAttachments(folder string, uid uint32) ([]mailbox.MailAttachment, error) {
	fake.folder, fake.uid = folder, uid
	return fake.attachments, fake.listErr
}

func (fake *fakeMailAttachmentSource) ImportMessageAttachment(folder string, uid uint32, index int) (mailbox.MailAttachmentPart, error) {
	fake.folder, fake.uid, fake.index = folder, uid, index
	return fake.part, fake.importErr
}

func withFakeMailAttachmentSource(t *testing.T, source mailAttachmentSource, available bool) {
	t.Helper()
	previous := mailAttachmentSourceFactory
	mailAttachmentSourceFactory = func() (mailAttachmentSource, bool) { return source, available }
	t.Cleanup(func() { mailAttachmentSourceFactory = previous })
}

func TestHandleMailAttachmentsListsMetadata(t *testing.T) {
	fake := &fakeMailAttachmentSource{attachments: []mailbox.MailAttachment{
		{Index: 0, FileName: "befund.txt", ContentType: "text/plain", SizeBytes: 12},
		{Index: 1, FileName: "gross.bin", ContentType: "application/octet-stream", SizeBytes: 20, TooLarge: true},
	}}
	withFakeMailAttachmentSource(t, fake, true)

	recorder := httptest.NewRecorder()
	HandleMailAttachments(recorder, httptest.NewRequest(http.MethodGet, "/v1/mail/attachments?folder=INBOX&uid=7", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("list attachments returned %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Attachments []mailbox.MailAttachment `json:"attachments"`
		Count       int                      `json:"count"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode attachments: %v", err)
	}
	if payload.Count != 2 || len(payload.Attachments) != 2 {
		t.Fatalf("attachment list is wrong: %s", recorder.Body.String())
	}
	if payload.Attachments[0].FileName != "befund.txt" || !payload.Attachments[1].TooLarge {
		t.Fatalf("attachment metadata did not round-trip: %s", recorder.Body.String())
	}
	if fake.folder != "INBOX" || fake.uid != 7 {
		t.Fatalf("handler asked for folder=%q uid=%d", fake.folder, fake.uid)
	}
}

func TestHandleMailAttachmentsImportsIntoSphere(t *testing.T) {
	initTestSphereEnv(t)
	ownerID := createAttachmentOwner(t)
	fake := &fakeMailAttachmentSource{part: mailbox.MailAttachmentPart{
		MailAttachment: mailbox.MailAttachment{Index: 0, FileName: "beleg.txt", ContentType: "text/plain", SizeBytes: 5},
		Data:           []byte("Beleg"),
	}}
	withFakeMailAttachmentSource(t, fake, true)

	body, _ := json.Marshal(map[string]interface{}{"folder": "INBOX", "uid": 7, "index": 0, "object_id": ownerID})
	recorder := httptest.NewRecorder()
	HandleMailAttachments(recorder, httptest.NewRequest(http.MethodPost, "/v1/mail/attachments", bytes.NewReader(body)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("import returned %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Attachment struct {
			ID       string `json:"id"`
			FileName string `json:"file_name"`
		} `json:"attachment"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode import response: %v", err)
	}
	if payload.Status != "imported" || payload.Attachment.ID == "" || payload.Attachment.FileName != "beleg.txt" {
		t.Fatalf("import response is incomplete: %s", recorder.Body.String())
	}
	if fake.folder != "INBOX" || fake.uid != 7 || fake.index != 0 {
		t.Fatalf("import asked for folder=%q uid=%d index=%d", fake.folder, fake.uid, fake.index)
	}

	list, err := globalAttachmentsEng.ListByObject(ownerID)
	if err != nil {
		t.Fatalf("ListByObject: %v", err)
	}
	if len(list) != 1 || list[0].FileName != "beleg.txt" {
		t.Fatalf("imported attachment is not in the store: %+v", list)
	}
	_, data, err := globalAttachmentsEng.Open(list[0].ID)
	if err != nil || string(data) != "Beleg" {
		t.Fatalf("imported bytes are wrong: %v %q", err, data)
	}
}

func TestHandleMailAttachmentsRefusals(t *testing.T) {
	initTestSphereEnv(t)
	ownerID := createAttachmentOwner(t)

	t.Run("missing fields", func(t *testing.T) {
		withFakeMailAttachmentSource(t, &fakeMailAttachmentSource{}, true)
		for _, body := range []string{
			`{"uid":7,"index":0,"object_id":"` + ownerID + `"}`,
			`{"uid":0,"index":0,"object_id":"` + ownerID + `"}`,
			`{"uid":7,"index":-1,"object_id":"` + ownerID + `"}`,
			`{"uid":7,"index":0}`,
			`{"uid":7,"index":0,"object_id":"` + ownerID + `","unexpected":true}`,
		} {
			recorder := httptest.NewRecorder()
			HandleMailAttachments(recorder, httptest.NewRequest(http.MethodPost, "/v1/mail/attachments", bytes.NewReader([]byte(body))))
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("payload %s returned %d, want 400", body, recorder.Code)
			}
		}
	})

	t.Run("oversized attachment", func(t *testing.T) {
		withFakeMailAttachmentSource(t, &fakeMailAttachmentSource{
			part:      mailbox.MailAttachmentPart{MailAttachment: mailbox.MailAttachment{Index: 0, TooLarge: true}},
			importErr: mailbox.ErrMailAttachmentTooLarge,
		}, true)
		body, _ := json.Marshal(map[string]interface{}{"uid": 7, "index": 0, "object_id": ownerID})
		recorder := httptest.NewRecorder()
		HandleMailAttachments(recorder, httptest.NewRequest(http.MethodPost, "/v1/mail/attachments", bytes.NewReader(body)))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("oversized import returned %d, want 400", recorder.Code)
		}
	})

	t.Run("mailbox failure", func(t *testing.T) {
		withFakeMailAttachmentSource(t, &fakeMailAttachmentSource{importErr: errors.New("imap down")}, true)
		body, _ := json.Marshal(map[string]interface{}{"uid": 7, "index": 0, "object_id": ownerID})
		recorder := httptest.NewRecorder()
		HandleMailAttachments(recorder, httptest.NewRequest(http.MethodPost, "/v1/mail/attachments", bytes.NewReader(body)))
		if recorder.Code != http.StatusBadGateway {
			t.Fatalf("mailbox failure returned %d, want 502", recorder.Code)
		}
	})

	t.Run("service unavailable", func(t *testing.T) {
		withFakeMailAttachmentSource(t, nil, false)
		recorder := httptest.NewRecorder()
		HandleMailAttachments(recorder, httptest.NewRequest(http.MethodGet, "/v1/mail/attachments?uid=7", nil))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("missing service returned %d, want 503", recorder.Code)
		}
	})

	t.Run("wrong method", func(t *testing.T) {
		withFakeMailAttachmentSource(t, &fakeMailAttachmentSource{}, true)
		recorder := httptest.NewRecorder()
		HandleMailAttachments(recorder, httptest.NewRequest(http.MethodPut, "/v1/mail/attachments", nil))
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Fatalf("PUT returned %d, want 405", recorder.Code)
		}
	})
}
