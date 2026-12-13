package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/Ferousco-dev/mailx/internal/api/emails"
	"github.com/Ferousco-dev/mailx/internal/api/httpx"
	"github.com/Ferousco-dev/mailx/internal/api/limits"

	stdmail "net/mail"

	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/dkim"
	"github.com/Ferousco-dev/mailx/internal/mail"
	"github.com/Ferousco-dev/mailx/internal/smtp"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

func submissionAddr() string {
	return os.Getenv("MAILX_SUBMISSION_ADDR")
}

// submissionEnvelope combines the SMTP envelope with the parsed message
// headers: the envelope MAIL FROM is authoritative for the return path
// (the header From can legitimately differ), but the VISIBLE recipient
// structure (to/cc) must come from the headers, not the envelope — a
// normal MUA never sends a Bcc header line at all, so any RCPT TO address
// that is not also in the parsed To/Cc headers is a hidden Bcc recipient
// and must stay invisible in the outgoing message while still being
// delivered to. Putting the full envelope into `to` would instead leak
// every Bcc address into the visible To header once outbound.Build
// rebuilds the message from these fields.
//
// Comparison uses each address's parsed mailbox, not the raw strings: RCPT
// TO paths are always bracket-form ("<user@example.com>") while parsed
// headers are bare or display-name form ("user@example.com" /
// "Name <user@example.com>") — an exact-string comparison never matches,
// so every visible recipient would incorrectly be re-added as Bcc too
// (double-counted, and delivered twice).
// submissionEnvelope extracts the authoritative SMTP envelope (MAIL FROM and
// RCPT TO) separately from the visible RFC 5322 To/Cc headers (RFC 5321
// §2.3.1/§3.6.3). Delivery routes strictly to envelopeRecipients; addresses
// present only in To/Cc headers are preserved as headers but never delivered to.
func submissionEnvelope(s smtp.Session, m mail.Message) (from string, envelopeRecipients, to, cc, bcc []string) {
	from = s.Envelope.MailFrom
	if from == "" {
		from = m.From
	}
	to, cc = m.To, m.Cc
	if len(s.Envelope.Recipients) == 0 {
		return from, nil, to, cc, m.Bcc
	}
	envelopeRecipients = append([]string(nil), s.Envelope.Recipients...)
	visible := make(map[string]bool, len(to)+len(cc))
	for _, addr := range to {
		visible[normalizeMailboxKey(addr)] = true
	}
	for _, addr := range cc {
		visible[normalizeMailboxKey(addr)] = true
	}
	for _, addr := range s.Envelope.Recipients {
		if !visible[normalizeMailboxKey(addr)] {
			bcc = append(bcc, addr)
		}
	}
	return from, envelopeRecipients, to, cc, bcc
}

// mapSubmissionError translates API errors from SubmissionAcceptor into RFC
// 5321/2034 SMTP rejection codes so permanent client errors (4xx except 429)
// fail fast with 5xx instead of causing infinite 451 client retries.
func mapSubmissionError(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *httpx.APIError
	if !errors.As(err, &apiErr) {
		return err
	}
	status := httpx.ErrorStatus[apiErr.Type]
	switch status {
	case http.StatusTooManyRequests:
		return &smtp.RejectError{Code: 451, Enhanced: "4.7.1", Message: "Rate limit exceeded; retry later"}
	case http.StatusUnauthorized, http.StatusForbidden:
		return &smtp.RejectError{Code: 550, Enhanced: "5.7.1", Message: "Sender or recipient policy rejected"}
	case http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return &smtp.RejectError{Code: 554, Enhanced: "5.6.0", Message: "Message rejected"}
	default:
		if status >= 400 && status < 500 {
			return &smtp.RejectError{Code: 554, Enhanced: "5.6.0", Message: "Message rejected"}
		}
		return err
	}
}

// normalizeMailboxKey extracts just the bare mailbox (lower-cased) from any
// of RCPT TO's bracket form, a bare header address, or a display-name
// header address, so the same recipient compares equal regardless of which
// of those three forms it arrived in. Falls back to the trimmed, lower-cased
// input unchanged if it doesn't parse — a comparison key must never fail
// outright here, since an unparseable address should still end up
// somewhere (as Bcc, the conservative default) rather than panicking or
// being silently dropped.
func normalizeMailboxKey(addr string) string {
	if parsed, err := stdmail.ParseAddress(addr); err == nil {
		return strings.ToLower(parsed.Address)
	}
	return strings.ToLower(strings.TrimSpace(addr))
}

func runSubmissionReceiver(ctx context.Context, db *database.DB, store *storage.FileStore, dkimSvc *dkim.Service, abuse *limits.AbuseControls, authSvc *auth.Service, msgDomain string, o obs) error {
	addr := submissionAddr()
	certFile := os.Getenv("MAILX_SUBMISSION_TLS_CERT")
	keyFile := os.Getenv("MAILX_SUBMISSION_TLS_KEY")
	if addr == "" || certFile == "" || keyFile == "" {
		if addr != "" {
			o.Log.Warn("submission_disabled", "detail", "MAILX_SUBMISSION_TLS_CERT/MAILX_SUBMISSION_TLS_KEY not set")
		}
		<-ctx.Done()
		return nil
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return err
	}
	l, err := tls.Listen("tcp", addr, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		return err
	}
	o.Log.Info("submission_listening", "addr", addr)

	acceptor := emails.NewSubmissionAcceptor(db, store, dkimSvc, abuse, msgDomain)
	cfg := o.smtpConfig()
	cfg.RequireAuth = true
	cfg.Authenticator = func(_, pass string) (string, bool) {
		key, err := authSvc.Authenticate(context.Background(), pass)
		if err != nil {
			return "", false
		}
		for _, sc := range key.Scopes {
			if sc == string(auth.ScopeEmailsSend) {
				return key.TenantID, true
			}
		}
		return "", false
	}
	sink := func(s smtp.Session, m mail.Message) error {
		from, envRecips, to, cc, bcc := submissionEnvelope(s, m)
		_, err := acceptor.AcceptSubmission(context.Background(), s.TenantID, from, envRecips, to, cc, bcc, m.ReplyTo, m.Subject, m.TextBody, m.HTMLBody, m.Attachments)
		return mapSubmissionError(err)
	}
	server, err := smtp.NewServer(cfg, sink)
	if err != nil {
		l.Close()
		return err
	}
	go func() {
		<-ctx.Done()
		l.Close()
	}()
	if err := server.Serve(l); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}
