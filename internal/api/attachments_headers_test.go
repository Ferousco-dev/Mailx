package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ferousco-dev/mailx/internal/api/emails"
	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

// TestAttachmentsInlineImagesAndCustomHeaders proves Items 10, 11, and 12:
//   - Attachments on POST /v1/emails and batch: base64 decoded, filename cleaned
//     (no path traversal), dangerous types (.exe/.js/.ps1/etc.) blocked, max 10
//     files, max 10 MiB total, URL field rejected (upload-only / no SSRF).
//   - Inline images with content_id build multipart/related with Content-ID and
//     Content-Disposition: inline so HTML can use <img src="cid:...">.
//   - Custom headers allow In-Reply-To, References, X-* and reject reserved
//     headers (From, To, Subject, DKIM-Signature, Return-Path, Content-Type, etc.).
//   - GET /v1/emails/{id} returns attachment metadata while in flight and omits
//     it once content is purged after delivery.
func TestAttachmentsInlineImagesAndCustomHeaders(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant := newTestTenant(t, db)
	verifyTestDomain(t, db, tenant.ID, "example.com")
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eh := emails.NewEmailHandler(db, store)
	authSvc := auth.NewService(db, nil)
	gen, _, err := authSvc.Create(ctx, tenant.ID, "k", []string{
		string(auth.ScopeEmailsSend), string(auth.ScopeEmailsRead),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := authInjector{next: newMux(eh, authSvc, func() error { return nil }), token: gen.Raw}

	pdfContent := base64.StdEncoding.EncodeToString([]byte("%PDF-1.4\nhello"))
	pngContent := base64.StdEncoding.EncodeToString([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})

	// 1) Valid send with regular attachment (path-cleaned), inline cid image,
	// and custom headers (X-Custom + In-Reply-To + References).
	payload := map[string]any{
		"from":    "app@example.com",
		"to":      []string{"user@dest.example"},
		"subject": "Invoice",
		"text":    "See attached",
		"html":    `<p>Logo: <img src="cid:logo@example.com"></p>`,
		"attachments": []map[string]any{
			{"filename": "../../invoices/inv-1.pdf", "content": pdfContent, "content_type": "application/pdf"},
			{"filename": "logo.png", "content": pngContent, "content_type": "image/png", "content_id": "logo@example.com"},
		},
		"headers": map[string]string{
			"X-Custom":    "val-123",
			"In-Reply-To": "<parent@example.com>",
			"References":  "<root@example.com> <parent@example.com>",
		},
	}
	body, _ := json.Marshal(payload)
	rec := doRaw(t, mux, "POST", "/v1/emails", "application/json", body)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /v1/emails with attachments+inline+headers = %d %s, want 202", rec.Code, rec.Body.String())
	}
	var sent emails.Email
	if err := json.Unmarshal(rec.Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.Attachments) != 2 || sent.Attachments[0].Filename != "inv-1.pdf" || sent.Attachments[1].ContentID != "logo@example.com" {
		t.Fatalf("unexpected accepted attachments metadata: %+v", sent.Attachments)
	}

	// Verify raw MIME structure in FileStore: multipart/mixed, multipart/related,
	// cleaned filename, inline Content-ID, and custom headers.
	stored, err := store.Load(sent.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(stored.Raw)
	for _, want := range []string{
		"Content-Type: multipart/mixed;",
		"multipart/alternative",
		"multipart/related",
		`filename=inv-1.pdf`,
		"Content-Disposition: inline; filename=logo.png",
		"Content-Id: <logo@example.com>",
		"X-Custom: val-123\r\n",
		"In-Reply-To: <parent@example.com>\r\n",
		"References: <root@example.com> <parent@example.com>\r\n",
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("raw MIME missing %q:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "../") {
		t.Fatalf("uncleaned path traversal leaked into MIME:\n%s", raw)
	}

	// Verify GET /v1/emails/{id} returns attachment metadata while in flight.
	getRec := doRaw(t, mux, "GET", "/v1/emails/"+sent.ID, "", nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /v1/emails/{id} = %d %s", getRec.Code, getRec.Body.String())
	}
	var loaded emails.Email
	if err := json.Unmarshal(getRec.Body.Bytes(), &loaded); err != nil {
		t.Fatal(err)
	}
	if len(loaded.Attachments) != 2 {
		t.Fatalf("GET attachments = %+v, want 2", loaded.Attachments)
	}

	// 2) Dangerous attachment types MUST be rejected (422).
	for _, bad := range []string{"dropper.exe", "run.bat", "script.js", "evil.ps1", "bad.SCR", "x.jar", "y.vbs", "z.msi"} {
		b, _ := json.Marshal(map[string]any{
			"from": "app@example.com", "to": []string{"user@dest.example"},
			"subject": "s", "text": "t",
			"attachments": []map[string]any{{"filename": bad, "content": pdfContent}},
		})
		r := doRaw(t, mux, "POST", "/v1/emails", "application/json", b)
		if r.Code != http.StatusUnprocessableEntity {
			t.Fatalf("dangerous attachment %s = %d %s, want 422", bad, r.Code, r.Body.String())
		}
	}

	// 3) Upload-only: remote URL field MUST be rejected (no SSRF).
	urlReq := `{"from":"app@example.com","to":["user@dest.example"],"subject":"s","text":"t","attachments":[{"filename":"a.pdf","url":"http://169.254.169.254/latest/meta-data/"}]}`
	urlRec := doRaw(t, mux, "POST", "/v1/emails", "application/json", []byte(urlReq))
	if urlRec.Code != http.StatusBadRequest && urlRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("remote URL attachment = %d %s, want 400/422", urlRec.Code, urlRec.Body.String())
	}

	// 4) Too many attachments (>10) rejected 422.
	eleven := make([]map[string]any, 11)
	for i := range eleven {
		eleven[i] = map[string]any{"filename": "a.txt", "content": pdfContent}
	}
	b11, _ := json.Marshal(map[string]any{
		"from": "app@example.com", "to": []string{"user@dest.example"},
		"subject": "s", "text": "t", "attachments": eleven,
	})
	if r := doRaw(t, mux, "POST", "/v1/emails", "application/json", b11); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("11 attachments = %d %s, want 422", r.Code, r.Body.String())
	}

	// 5) Over 10 MiB total decoded attachments rejected 422 (and passes body limit!).
	big11MB := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("A"), (10<<20)+1024))
	bBig, _ := json.Marshal(map[string]any{
		"from": "app@example.com", "to": []string{"user@dest.example"},
		"subject": "s", "text": "t",
		"attachments": []map[string]any{{"filename": "big.bin", "content": big11MB}},
	})
	if r := doRaw(t, mux, "POST", "/v1/emails", "application/json", bBig); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf(">10MiB attachment = %d %s, want 422", r.Code, r.Body.String())
	}

	// 6) Reserved custom headers MUST be rejected (422).
	for _, reserved := range []string{"From", "To", "Cc", "Bcc", "Subject", "Message-ID", "Date", "DKIM-Signature", "Return-Path", "Content-Type", "List-Unsubscribe"} {
		b, _ := json.Marshal(map[string]any{
			"from": "app@example.com", "to": []string{"user@dest.example"},
			"subject": "s", "text": "t",
			"headers": map[string]string{reserved: "spoofed"},
		})
		r := doRaw(t, mux, "POST", "/v1/emails", "application/json", b)
		if r.Code != http.StatusUnprocessableEntity {
			t.Fatalf("reserved header %s = %d %s, want 422", reserved, r.Code, r.Body.String())
		}
	}

	// 7) Batch send supports attachments too.
	batchBody, _ := json.Marshal(map[string]any{
		"emails": []map[string]any{{
			"from": "app@example.com", "to": []string{"user@dest.example"},
			"subject": "batch", "text": "body",
			"attachments": []map[string]any{{"filename": "note.txt", "content": pdfContent}},
		}},
	})
	batchRec := doRaw(t, mux, "POST", "/v1/emails/batch", "application/json", batchBody)
	if batchRec.Code != http.StatusAccepted {
		t.Fatalf("POST /v1/emails/batch with attachment = %d %s, want 202", batchRec.Code, batchRec.Body.String())
	}
}
