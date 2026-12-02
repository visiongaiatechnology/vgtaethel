package handlers

// HTTP contract for reading one full mail message. The real service dials IMAP; the
// service is injected here so the wire shape and the refusal paths are tested offline.

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go-aethel/mailbox"
)

type fakeMailMessageService struct {
	message mailbox.StoredMessage
	err     error
	folder  string
	uid     uint32
}

func (fake *fakeMailMessageService) GetMessage(folder string, uid uint32) (mailbox.StoredMessage, error) {
	fake.folder = folder
	fake.uid = uid
	return fake.message, fake.err
}

func withFakeMailMessageService(t *testing.T, service mailMessageService, available bool) *fakeMailMessageService {
	t.Helper()
	previous := mailMessageServiceFactory
	mailMessageServiceFactory = func() (mailMessageService, bool) { return service, available }
	t.Cleanup(func() { mailMessageServiceFactory = previous })
	if fake, ok := service.(*fakeMailMessageService); ok {
		return fake
	}
	return nil
}

func TestHandleMailMessageReturnsFullMessage(t *testing.T) {
	fake := &fakeMailMessageService{message: mailbox.StoredMessage{
		UID:       7,
		Folder:    "INBOX",
		From:      "someone@example.test",
		To:        []string{"operator@example.test"},
		Subject:   "Projektunterlagen",
		Date:      time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC),
		TextBody:  "Anbei die Unterlagen.\nRückmeldung bis Freitag erbeten.",
		SpamScore: 4,
		SpamClass: "HAM",
	}}
	withFakeMailMessageService(t, fake, true)

	recorder := httptest.NewRecorder()
	HandleMailMessage(recorder, httptest.NewRequest(http.MethodGet, "/v1/mail/message?folder=INBOX&uid=7", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("message read returned %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Message struct {
			Subject   string `json:"subject"`
			From      string `json:"from"`
			TextBody  string `json:"text_body"`
			UID       uint32 `json:"uid"`
			SpamScore int    `json:"spam_score"`
			SpamClass string `json:"spam_class"`
		} `json:"message"`
		CalendarCandidates []any `json:"calendar_candidates"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode message payload: %v", err)
	}
	if payload.Message.Subject != "Projektunterlagen" || !strings.Contains(payload.Message.TextBody, "Freitag") {
		t.Fatalf("message body did not round-trip: %+v", payload.Message)
	}
	if payload.Message.UID != 7 || payload.Message.SpamClass != "HAM" || payload.Message.SpamScore != 4 {
		t.Fatalf("message metadata did not round-trip: %+v", payload.Message)
	}
	if payload.CalendarCandidates == nil {
		t.Fatal("calendar_candidates should be an array even when empty")
	}
	if fake.folder != "INBOX" || fake.uid != 7 {
		t.Fatalf("handler asked for folder=%q uid=%d", fake.folder, fake.uid)
	}
}

func TestHandleMailMessageRefusals(t *testing.T) {
	t.Run("invalid uid", func(t *testing.T) {
		withFakeMailMessageService(t, &fakeMailMessageService{}, true)
		for _, query := range []string{"?folder=INBOX&uid=0", "?folder=INBOX&uid=abc", "?folder=INBOX"} {
			recorder := httptest.NewRecorder()
			HandleMailMessage(recorder, httptest.NewRequest(http.MethodGet, "/v1/mail/message"+query, nil))
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("%s returned %d, want 400", query, recorder.Code)
			}
		}
	})

	t.Run("service unavailable", func(t *testing.T) {
		withFakeMailMessageService(t, nil, false)
		recorder := httptest.NewRecorder()
		HandleMailMessage(recorder, httptest.NewRequest(http.MethodGet, "/v1/mail/message?folder=INBOX&uid=7", nil))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("missing service returned %d, want 503", recorder.Code)
		}
	})

	t.Run("fetch failure", func(t *testing.T) {
		withFakeMailMessageService(t, &fakeMailMessageService{err: errors.New("imap down")}, true)
		recorder := httptest.NewRecorder()
		HandleMailMessage(recorder, httptest.NewRequest(http.MethodGet, "/v1/mail/message?folder=INBOX&uid=7", nil))
		if recorder.Code != http.StatusBadGateway {
			t.Fatalf("fetch failure returned %d, want 502", recorder.Code)
		}
	})

	t.Run("wrong method", func(t *testing.T) {
		withFakeMailMessageService(t, &fakeMailMessageService{}, true)
		recorder := httptest.NewRecorder()
		HandleMailMessage(recorder, httptest.NewRequest(http.MethodPost, "/v1/mail/message", nil))
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST returned %d, want 405", recorder.Code)
		}
	})
}
