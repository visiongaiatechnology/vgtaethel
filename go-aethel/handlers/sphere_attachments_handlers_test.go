package handlers

// HTTP contract for binary attachments (SPH-035). Engine semantics (dedupe, integrity,
// tombstones, type guards) live in sphere/attachments/attachments_engine_test.go; here the
// multipart wire format, the download headers and the refusal paths are pinned.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"go-aethel/sphere"
	"go-aethel/sphere/attachments"
)

func uploadAttachment(t *testing.T, objectID string, filename string, contentType string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if objectID != "" {
		if err := writer.WriteField("object_id", objectID); err != nil {
			t.Fatalf("write field: %v", err)
		}
	}
	partHeader := make(textproto.MIMEHeader)
	partHeader.Set("Content-Disposition", `form-data; name="file"; filename="`+filename+`"`)
	if contentType != "" {
		partHeader.Set("Content-Type", contentType)
	}
	part, err := writer.CreatePart(partHeader)
	if err != nil {
		t.Fatalf("create part: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write part: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/sphere/attachments", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	HandleSphereAttachments(recorder, request)
	return recorder
}

func createAttachmentOwner(t *testing.T) string {
	t.Helper()
	document := createRelationTestDocument(t, "Anhang-Besitzer")
	return document.ID
}

func TestSphereAttachmentsUploadListDownload(t *testing.T) {
	initTestSphereEnv(t)
	ownerID := createAttachmentOwner(t)
	payload := []byte("<script>alert(1)</script>")

	recorder := uploadAttachment(t, ownerID, "beweis.html", "text/html", payload)
	if recorder.Code != http.StatusOK {
		t.Fatalf("upload returned %d: %s", recorder.Code, recorder.Body.String())
	}
	var created struct {
		Attachment sphere.AttachmentObject `json:"attachment"`
		Status     string                  `json:"status"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode upload: %v", err)
	}
	if created.Status != "stored" || created.Attachment.ID == "" {
		t.Fatalf("unexpected upload response: %s", recorder.Body.String())
	}
	if created.Attachment.ContentType != "text/html" {
		t.Fatalf("declared metadata not recorded: %+v", created.Attachment)
	}

	listRecorder := httptest.NewRecorder()
	HandleSphereAttachments(listRecorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/attachments?object="+ownerID, nil))
	if listRecorder.Code != http.StatusOK {
		t.Fatalf("list returned %d: %s", listRecorder.Code, listRecorder.Body.String())
	}
	var listed struct {
		Attachments []sphere.AttachmentObject `json:"attachments"`
		Count       int                       `json:"count"`
	}
	if err := json.Unmarshal(listRecorder.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listed.Count != 1 || len(listed.Attachments) != 1 {
		t.Fatalf("owner list returned %d attachments: %s", listed.Count, listRecorder.Body.String())
	}

	// The declared text/html must not become the served type: an uploaded document must
	// not execute on the application origin.
	downloadRecorder := httptest.NewRecorder()
	HandleSphereAttachments(downloadRecorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/attachments?id="+created.Attachment.ID+"&download=1", nil))
	if downloadRecorder.Code != http.StatusOK {
		t.Fatalf("download returned %d: %s", downloadRecorder.Code, downloadRecorder.Body.String())
	}
	if contentType := downloadRecorder.Header().Get("Content-Type"); contentType != "application/octet-stream" {
		t.Fatalf("download content type = %q, want application/octet-stream", contentType)
	}
	if nosniff := downloadRecorder.Header().Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("download is missing nosniff: %q", nosniff)
	}
	if disposition := downloadRecorder.Header().Get("Content-Disposition"); !strings.HasPrefix(disposition, "attachment;") || !strings.Contains(disposition, "beweis") {
		t.Fatalf("download disposition is not an attachment with the stored name: %q", disposition)
	}
	if !bytes.Equal(downloadRecorder.Body.Bytes(), payload) {
		t.Fatalf("downloaded bytes differ from the upload: %q", downloadRecorder.Body.String())
	}

	metadataRecorder := httptest.NewRecorder()
	HandleSphereAttachments(metadataRecorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/attachments?id="+created.Attachment.ID, nil))
	if metadataRecorder.Code != http.StatusOK || !strings.Contains(metadataRecorder.Body.String(), created.Attachment.ID) {
		t.Fatalf("metadata read failed: %d %s", metadataRecorder.Code, metadataRecorder.Body.String())
	}
}

func TestSphereAttachmentsRejectsInvalidUploads(t *testing.T) {
	initTestSphereEnv(t)
	ownerID := createAttachmentOwner(t)

	if recorder := uploadAttachment(t, "", "x.bin", "application/octet-stream", []byte("x")); recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing object_id returned %d, want 400: %s", recorder.Code, recorder.Body.String())
	}
	if recorder := uploadAttachment(t, ownerID, "empty.bin", "application/octet-stream", nil); recorder.Code != http.StatusBadRequest {
		t.Fatalf("empty file returned %d, want 400: %s", recorder.Code, recorder.Body.String())
	}
	if recorder := uploadAttachment(t, "DOC-MISSING", "x.bin", "application/octet-stream", []byte("x")); recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing owner returned %d, want 400: %s", recorder.Code, recorder.Body.String())
	}

	oversized := make([]byte, attachments.MaxAttachmentBytes+1)
	if recorder := uploadAttachment(t, ownerID, "big.bin", "application/octet-stream", oversized); recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload returned %d, want 413: %s", recorder.Code, recorder.Body.String())
	}

	noFile := httptest.NewRecorder()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("object_id", ownerID)
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, "/v1/sphere/attachments", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	HandleSphereAttachments(noFile, request)
	if noFile.Code != http.StatusBadRequest {
		t.Fatalf("missing file part returned %d, want 400: %s", noFile.Code, noFile.Body.String())
	}

	missingParam := httptest.NewRecorder()
	HandleSphereAttachments(missingParam, httptest.NewRequest(http.MethodGet, "/v1/sphere/attachments", nil))
	if missingParam.Code != http.StatusBadRequest {
		t.Fatalf("GET without object/id returned %d, want 400", missingParam.Code)
	}

	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		recorder := httptest.NewRecorder()
		HandleSphereAttachments(recorder, httptest.NewRequest(method, "/v1/sphere/attachments", nil))
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s returned %d, want 405", method, recorder.Code)
		}
	}
}

func TestSphereAttachmentsDeleteIsTombstone(t *testing.T) {
	initTestSphereEnv(t)
	ownerID := createAttachmentOwner(t)
	upload := uploadAttachment(t, ownerID, "temporaer.bin", "application/octet-stream", []byte("temporär"))
	if upload.Code != http.StatusOK {
		t.Fatalf("upload returned %d: %s", upload.Code, upload.Body.String())
	}
	var created struct {
		Attachment sphere.AttachmentObject `json:"attachment"`
	}
	_ = json.Unmarshal(upload.Body.Bytes(), &created)

	deleteRecorder := httptest.NewRecorder()
	HandleSphereAttachments(deleteRecorder, httptest.NewRequest(http.MethodDelete, "/v1/sphere/attachments?id="+created.Attachment.ID, nil))
	if deleteRecorder.Code != http.StatusOK {
		t.Fatalf("delete returned %d: %s", deleteRecorder.Code, deleteRecorder.Body.String())
	}

	afterRecorder := httptest.NewRecorder()
	HandleSphereAttachments(afterRecorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/attachments?object="+ownerID, nil))
	var after struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(afterRecorder.Body.Bytes(), &after)
	if after.Count != 0 {
		t.Fatalf("deleted attachment still listed: %s", afterRecorder.Body.String())
	}

	missing := httptest.NewRecorder()
	HandleSphereAttachments(missing, httptest.NewRequest(http.MethodDelete, "/v1/sphere/attachments?id=ATT-MISSING", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("delete of a missing attachment returned %d, want 404", missing.Code)
	}
}

func TestSphereAttachmentsPruneReclaimsDeletedBlobs(t *testing.T) {
	initTestSphereEnv(t)
	ownerID := createAttachmentOwner(t)

	uploadAndReadID := func(filename, body string) string {
		recorder := uploadAttachment(t, ownerID, filename, "text/plain", []byte(body))
		if recorder.Code != http.StatusOK {
			t.Fatalf("upload %s returned %d: %s", filename, recorder.Code, recorder.Body.String())
		}
		var payload struct {
			Attachment struct {
				ID string `json:"id"`
			} `json:"attachment"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode upload: %v", err)
		}
		if payload.Attachment.ID == "" {
			t.Fatalf("upload response has no attachment id: %s", recorder.Body.String())
		}
		return payload.Attachment.ID
	}

	firstID := uploadAndReadID("eins.txt", "eins")
	secondID := uploadAndReadID("zwei.txt", "zwei")

	del := httptest.NewRecorder()
	HandleSphereAttachments(del, httptest.NewRequest(http.MethodDelete, "/v1/sphere/attachments?id="+firstID, nil))
	if del.Code != http.StatusOK {
		t.Fatalf("delete returned %d: %s", del.Code, del.Body.String())
	}

	prune := httptest.NewRecorder()
	HandleSphereAttachments(prune, httptest.NewRequest(http.MethodPost, "/v1/sphere/attachments?prune=1", nil))
	if prune.Code != http.StatusOK {
		t.Fatalf("prune returned %d: %s", prune.Code, prune.Body.String())
	}
	var pruned struct {
		Status  string `json:"status"`
		Removed int    `json:"removed"`
	}
	if err := json.Unmarshal(prune.Body.Bytes(), &pruned); err != nil {
		t.Fatalf("decode prune: %v", err)
	}
	if pruned.Status != "pruned" || pruned.Removed != 1 {
		t.Fatalf("first prune = %+v, want exactly the one orphaned blob", pruned)
	}

	list := httptest.NewRecorder()
	HandleSphereAttachments(list, httptest.NewRequest(http.MethodGet, "/v1/sphere/attachments?object="+ownerID, nil))
	if list.Code != http.StatusOK {
		t.Fatalf("list after prune returned %d: %s", list.Code, list.Body.String())
	}
	var listed struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(list.Body.Bytes(), &listed)
	if listed.Count != 1 {
		t.Fatalf("live attachment disappeared from the list: %s", list.Body.String())
	}

	download := httptest.NewRecorder()
	HandleSphereAttachments(download, httptest.NewRequest(http.MethodGet, "/v1/sphere/attachments?id="+secondID+"&download=1", nil))
	if download.Code != http.StatusOK || download.Body.String() != "zwei" {
		t.Fatalf("live attachment is unreadable after prune: %d %q", download.Code, download.Body.String())
	}

	again := httptest.NewRecorder()
	HandleSphereAttachments(again, httptest.NewRequest(http.MethodPost, "/v1/sphere/attachments?prune=1", nil))
	if again.Code != http.StatusOK {
		t.Fatalf("second prune returned %d: %s", again.Code, again.Body.String())
	}
	var secondPrune struct {
		Removed int `json:"removed"`
	}
	_ = json.Unmarshal(again.Body.Bytes(), &secondPrune)
	if secondPrune.Removed != 0 {
		t.Fatalf("second prune removed %d files, want 0", secondPrune.Removed)
	}
}

func TestSphereAttachmentsStatsEndpoint(t *testing.T) {
	initTestSphereEnv(t)
	ownerID := createAttachmentOwner(t)

	upload := func(filename, body string) {
		recorder := uploadAttachment(t, ownerID, filename, "text/plain", []byte(body))
		if recorder.Code != http.StatusOK {
			t.Fatalf("upload %s returned %d: %s", filename, recorder.Code, recorder.Body.String())
		}
	}
	upload("eins.txt", "eins")
	upload("zwei.txt", "zwei")

	var firstID string
	list := httptest.NewRecorder()
	HandleSphereAttachments(list, httptest.NewRequest(http.MethodGet, "/v1/sphere/attachments?object="+ownerID, nil))
	var listed struct {
		Attachments []struct {
			ID string `json:"id"`
		} `json:"attachments"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Attachments) != 2 {
		t.Fatalf("expected two attachments, got %s", list.Body.String())
	}
	firstID = listed.Attachments[0].ID

	del := httptest.NewRecorder()
	HandleSphereAttachments(del, httptest.NewRequest(http.MethodDelete, "/v1/sphere/attachments?id="+firstID, nil))
	if del.Code != http.StatusOK {
		t.Fatalf("delete returned %d: %s", del.Code, del.Body.String())
	}

	readStats := func() struct {
		LiveObjects int   `json:"live_objects"`
		LiveBytes   int64 `json:"live_bytes"`
		BlobFiles   int   `json:"blob_files"`
		QuotaBytes  int64 `json:"quota_bytes"`
		OrphanFiles int   `json:"orphan_files"`
	} {
		recorder := httptest.NewRecorder()
		HandleSphereAttachments(recorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/attachments?stats=1", nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("stats returned %d: %s", recorder.Code, recorder.Body.String())
		}
		var payload struct {
			Stats struct {
				LiveObjects int   `json:"live_objects"`
				LiveBytes   int64 `json:"live_bytes"`
				BlobFiles   int   `json:"blob_files"`
				QuotaBytes  int64 `json:"quota_bytes"`
				OrphanFiles int   `json:"orphan_files"`
			} `json:"stats"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode stats: %v", err)
		}
		return payload.Stats
	}

	before := readStats()
	if before.LiveObjects != 1 || before.LiveBytes <= 0 || before.BlobFiles != 2 || before.OrphanFiles != 1 {
		t.Fatalf("stats before prune are wrong: %+v", before)
	}
	if before.QuotaBytes != attachments.MaxAttachmentStoreBytes {
		t.Fatalf("stats do not report the enforced quota: %+v", before)
	}

	prune := httptest.NewRecorder()
	HandleSphereAttachments(prune, httptest.NewRequest(http.MethodPost, "/v1/sphere/attachments?prune=1", nil))
	if prune.Code != http.StatusOK {
		t.Fatalf("prune returned %d: %s", prune.Code, prune.Body.String())
	}
	after := readStats()
	if after.OrphanFiles != 0 || after.LiveObjects != 1 || after.BlobFiles != 1 {
		t.Fatalf("stats after prune are wrong: %+v", after)
	}
}

func TestSphereAttachmentsJSONBase64Upload(t *testing.T) {
	initTestSphereEnv(t)
	ownerID := createAttachmentOwner(t)

	raw := []byte("Vertrauliches Protokoll V5")
	payload, _ := json.Marshal(map[string]string{
		"object_id":    ownerID,
		"file_name":    "protokoll.txt",
		"content_type": "text/plain",
		"data_base64":  base64.StdEncoding.EncodeToString(raw),
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/sphere/attachments", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	HandleSphereAttachments(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("JSON base64 upload returned %d: %s", rec.Code, rec.Body.String())
	}
	var res struct {
		Attachment struct {
			ID        string `json:"id"`
			FileName  string `json:"file_name"`
			SizeBytes int64  `json:"size_bytes"`
		} `json:"attachment"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode JSON attachment response: %v", err)
	}
	if res.Attachment.SizeBytes != int64(len(raw)) || res.Attachment.FileName != "protokoll.txt" {
		t.Fatalf("unexpected saved attachment metadata: %+v", res.Attachment)
	}

	dl := httptest.NewRecorder()
	HandleSphereAttachments(dl, httptest.NewRequest(http.MethodGet, "/v1/sphere/attachments?id="+res.Attachment.ID+"&download=1", nil))
	if dl.Code != http.StatusOK || dl.Body.String() != string(raw) {
		t.Fatalf("downloaded body mismatch: %d %q", dl.Code, dl.Body.String())
	}

	emptyPayload, _ := json.Marshal(map[string]string{
		"object_id":   ownerID,
		"file_name":   "empty.txt",
		"data_base64": "",
	})
	emptyReq := httptest.NewRequest(http.MethodPost, "/v1/sphere/attachments", bytes.NewReader(emptyPayload))
	emptyReq.Header.Set("Content-Type", "application/json")
	emptyRec := httptest.NewRecorder()
	HandleSphereAttachments(emptyRec, emptyReq)
	if emptyRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on empty base64 payload, got %d", emptyRec.Code)
	}
}
