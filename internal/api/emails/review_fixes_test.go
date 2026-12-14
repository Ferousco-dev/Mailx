package emails

import (
	"encoding/base64"
	"testing"
)

func TestAttachmentValidationBlocksDisguisedAndBrokenParts(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte("x"))
	bad := []AttachmentInput{
		{Filename: "a.exe.", Content: b64},
		{Filename: "a.exe. .", Content: b64},
		{Filename: "a.exe::$DATA", Content: b64},
		{Filename: "invoice‮exe.txt", Content: b64},
		{Filename: "x.bin", Content: b64, ContentType: "multipart/mixed"},
		{Filename: "x.eml", Content: b64, ContentType: "message/rfc822"},
		{Filename: "x.png", Content: b64, ContentID: "é\x01@x"},
	}
	for _, in := range bad {
		if _, err := decodeAndValidateAttachments([]AttachmentInput{in}); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}
	dup := []AttachmentInput{
		{Filename: "a.png", Content: b64, ContentID: "logo"},
		{Filename: "b.png", Content: b64, ContentID: "LOGO"},
	}
	if _, err := decodeAndValidateAttachments(dup); err == nil {
		t.Error("accepted duplicate content_id")
	}
	ok, err := decodeAndValidateAttachments([]AttachmentInput{{Filename: "r.txt", Content: b64, ContentType: "text/plain; charset=iso-8859-1"}})
	if err != nil || ok[0].ContentType != "text/plain; charset=iso-8859-1" {
		t.Fatalf("charset not kept: %+v %v", ok, err)
	}
}

func TestUnsubscribeMailtoMustBeOneAddress(t *testing.T) {
	for _, v := range []string{"x>, <https://evil.example", "a@b.com,c@d.com", "Name <a@b.com>", "mailto:a@b.com?subject=x"} {
		if _, ok := normalizeUnsubscribeMailto(v); ok {
			t.Errorf("accepted %q", v)
		}
	}
	if got, ok := normalizeUnsubscribeMailto("mailto:leave@example.com"); !ok || got != "mailto:leave@example.com" {
		t.Fatalf("got %q %v", got, ok)
	}
}
