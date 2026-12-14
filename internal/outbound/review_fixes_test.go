package outbound

import (
	"strings"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/mail"
)

func TestCustomHeaderRejectsControlBytesAndOverlongLines(t *testing.T) {
	if err := ValidateCustomHeaders(map[string]string{"X-A": "a\x1bb"}); err == nil {
		t.Fatal("control byte in header value was accepted")
	}
	if err := ValidateCustomHeaders(map[string]string{"X-A": strings.Repeat("é", 500)}); err == nil {
		t.Fatal("header longer than 998 characters once encoded was accepted")
	}
	if err := ValidateCustomHeaders(map[string]string{"X-A": "tab\tis fine"}); err != nil {
		t.Fatalf("tab rejected: %v", err)
	}
}

func TestInlineAttachmentWithoutHTMLIsSentAsAttachmentAndKeepsText(t *testing.T) {
	built, err := Build(Request{
		From: "a@example.com", To: []string{"b@example.com"}, Subject: "s", Text: "hello",
		Date:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Attachments: []Attachment{{Filename: "p.png", ContentType: "image/png", Content: []byte("png"), ContentID: "c1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(built.Raw, "multipart/related") {
		t.Fatalf("text-only email must not use multipart/related:\n%s", built.Raw)
	}
	m, err := mail.ParseMessage(built.Raw)
	if err != nil {
		t.Fatal(err)
	}
	if m.TextBody != "hello" || len(m.Attachments) != 1 {
		t.Fatalf("text=%q attachments=%d, want hello and 1", m.TextBody, len(m.Attachments))
	}
}

func TestInlineHTMLPartDoesNotReplaceTheBody(t *testing.T) {
	built, err := Build(Request{
		From: "a@example.com", To: []string{"b@example.com"}, Subject: "s", HTML: "<p>real</p>",
		Date:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Attachments: []Attachment{{Filename: "x.html", ContentType: "text/html", Content: []byte("<b>EVIL</b>"), ContentID: "c1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	m, err := mail.ParseMessage(built.Raw)
	if err != nil {
		t.Fatal(err)
	}
	if m.HTMLBody != "<p>real</p>" || len(m.Attachments) != 1 {
		t.Fatalf("html=%q attachments=%d, want the real body and 1 attachment", m.HTMLBody, len(m.Attachments))
	}
}
