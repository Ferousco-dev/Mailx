package main

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"
	"github.com/Ferousco-dev/mailx/internal/mail"
	"github.com/Ferousco-dev/mailx/internal/smtp"
)

func TestSubmissionEnvelopePreservesVisibleHeadersAndRoutesStrictlyByRCPTTO(t *testing.T) {
	// RCPT TO paths are authoritative for delivery; a header-only To address
	// that is NOT in RCPT TO must remain in visible To headers but NEVER enter
	// envelopeRecipients (H13).
	s := smtp.Session{Envelope: mail.Envelope{
		MailFrom:   "<envelope-sender@example.com>",
		Recipients: []string{"<to@example.com>", "<cc@example.com>", "<hidden-bcc@example.com>"},
	}}
	m := mail.Message{
		From: "header-from@example.com",
		To:   []string{"to@example.com", "bystander@other.com"},
		Cc:   []string{"Cc Person <cc@example.com>"},
	}

	from, envRecips, to, cc, bcc := submissionEnvelope(s, m)

	if from != "<envelope-sender@example.com>" {
		t.Fatalf("expected envelope MAIL FROM, got %q", from)
	}
	if !reflect.DeepEqual(envRecips, []string{"<to@example.com>", "<cc@example.com>", "<hidden-bcc@example.com>"}) {
		t.Fatalf("envelopeRecipients must equal RCPT TO only, got %v", envRecips)
	}
	if !reflect.DeepEqual(to, []string{"to@example.com", "bystander@other.com"}) {
		t.Fatalf("expected visible To to come from headers, got %v", to)
	}
	if !reflect.DeepEqual(cc, []string{"Cc Person <cc@example.com>"}) {
		t.Fatalf("expected visible Cc to come from headers, got %v", cc)
	}
	if !reflect.DeepEqual(bcc, []string{"<hidden-bcc@example.com>"}) {
		t.Fatalf("expected exactly the envelope-only recipient as Bcc, got %v", bcc)
	}
}

func TestSubmissionEnvelopeFallsBackToHeadersWhenEnvelopeEmpty(t *testing.T) {
	s := smtp.Session{}
	m := mail.Message{From: "header-from@example.com", To: []string{"to@example.com"}, Bcc: []string{"explicit-bcc@example.com"}}

	from, envRecips, to, cc, bcc := submissionEnvelope(s, m)

	if from != "header-from@example.com" {
		t.Fatalf("expected header From fallback, got %q", from)
	}
	if envRecips != nil {
		t.Fatalf("expected nil envelopeRecipients fallback, got %v", envRecips)
	}
	if !reflect.DeepEqual(to, []string{"to@example.com"}) {
		t.Fatalf("expected header To fallback, got %v", to)
	}
	if cc != nil {
		t.Fatalf("expected no Cc, got %v", cc)
	}
	if !reflect.DeepEqual(bcc, []string{"explicit-bcc@example.com"}) {
		t.Fatalf("expected header Bcc fallback, got %v", bcc)
	}
}

func TestMapSubmissionErrorDistinguishesPermanent5xxFromTransient4xx(t *testing.T) {
	permErr := mapSubmissionError(httpx.NewError(httpx.ErrValidation, "invalid_message", "bad"))
	var rej *smtp.RejectError
	if !errors.As(permErr, &rej) || rej.Code < 500 {
		t.Fatalf("422 validation error mapped to %v, want 5xx RejectError", permErr)
	}

	forbErr := mapSubmissionError(httpx.NewError(httpx.ErrForbidden, "domain_unverified", "denied"))
	rej = nil
	if !errors.As(forbErr, &rej) || rej.Code != 550 {
		t.Fatalf("403 forbidden error mapped to %v, want 550 RejectError", forbErr)
	}

	rateErr := mapSubmissionError(httpx.NewError(httpx.ErrRateLimited, "rate_limited", "slow down"))
	rej = nil
	if !errors.As(rateErr, &rej) || rej.Code != 451 {
		t.Fatalf("429 rate limit mapped to %v, want 451 RejectError", rateErr)
	}
}
