package handlers

// HTTP contract for mail attachments (SPH-173): list one message's attachments and import one
// into a Sphere object. The bytes never travel through JSON: the GET returns metadata, the
// POST fetches the selected attachment server-side and stores it with the existing
// content-addressed attachment engine.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"go-aethel/mailbox"
)

// mailAttachmentSource is the narrow mailbox contract. It is replaceable in tests; production
// uses the shared mailbox service.
type mailAttachmentSource interface {
	GetMessageAttachments(folder string, uid uint32) ([]mailbox.MailAttachment, error)
	ImportMessageAttachment(folder string, uid uint32, index int) (mailbox.MailAttachmentPart, error)
}

var mailAttachmentSourceFactory = func() (mailAttachmentSource, bool) {
	if mailbox.SharedService == nil {
		return nil, false
	}
	return mailbox.SharedService, true
}

func mailAttachmentFolder(r *http.Request) string {
	folder := strings.TrimSpace(r.URL.Query().Get("folder"))
	if folder == "" {
		return "INBOX"
	}
	return folder
}

// HandleMailAttachments lists and imports attachments of one mail.
func HandleMailAttachments(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	source, available := mailAttachmentSourceFactory()
	if !available || source == nil {
		writeJSONStatus(w, "mail service unavailable", http.StatusServiceUnavailable)
		return
	}

	switch r.Method {
	case http.MethodGet:
		uid64, err := strconv.ParseUint(r.URL.Query().Get("uid"), 10, 32)
		if err != nil || uid64 == 0 {
			writeJSONStatus(w, "invalid message uid", http.StatusBadRequest)
			return
		}
		attachments, err := source.GetMessageAttachments(mailAttachmentFolder(r), uint32(uid64))
		if err != nil {
			writeJSONStatus(w, "mail attachments could not be read", http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"attachments": attachments, "count": len(attachments)})

	case http.MethodPost:
		var incoming struct {
			Folder   string `json:"folder,omitempty"`
			UID      uint32 `json:"uid"`
			Index    int    `json:"index"`
			ObjectID string `json:"object_id"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&incoming); err != nil {
			writeJSONStatus(w, "invalid mail attachment import payload", http.StatusBadRequest)
			return
		}
		objectID := strings.TrimSpace(incoming.ObjectID)
		if incoming.UID == 0 || incoming.Index < 0 || objectID == "" {
			writeJSONStatus(w, "uid, index and object_id are required", http.StatusBadRequest)
			return
		}
		folder := strings.TrimSpace(incoming.Folder)
		if folder == "" {
			folder = "INBOX"
		}
		if _, sphereErr := getSphereService(); sphereErr != nil {
			sphereUnavailable(w, sphereErr)
			return
		}
		engine := globalAttachmentsEng
		if engine == nil {
			writeJSONStatus(w, "attachments engine is not initialised", http.StatusServiceUnavailable)
			return
		}
		part, err := source.ImportMessageAttachment(folder, incoming.UID, incoming.Index)
		if err != nil {
			if errors.Is(err, mailbox.ErrMailAttachmentNotFound) ||
				errors.Is(err, mailbox.ErrMailAttachmentTooLarge) ||
				errors.Is(err, mailbox.ErrMailAttachmentEmpty) {
				writeJSONStatus(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSONStatus(w, "mail attachment could not be fetched", http.StatusBadGateway)
			return
		}
		saved, err := engine.Save(objectID, part.FileName, part.ContentType, part.Data)
		if err != nil {
			writeJSONStatus(w, "mail attachment could not be imported: "+err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"attachment": saved, "status": "imported"})

	default:
		writeJSONStatus(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}
