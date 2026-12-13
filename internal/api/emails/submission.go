package emails

import (
	"context"

	"github.com/Ferousco-dev/mailx/internal/api/limits"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/dkim"
	"github.com/Ferousco-dev/mailx/internal/mail"
	"github.com/Ferousco-dev/mailx/internal/outbound"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

type SubmissionAcceptor struct{ h *EmailHandler }

func NewSubmissionAcceptor(db *database.DB, store *storage.FileStore, dkimSvc *dkim.Service, abuse *limits.AbuseControls, msgDomain string) *SubmissionAcceptor {
	h := NewEmailHandler(db, store)
	h.DKIM = dkimSvc
	h.Abuse = abuse
	if msgDomain != "" {
		h.MsgDomain = msgDomain
	}
	return &SubmissionAcceptor{h: h}
}

func (a *SubmissionAcceptor) Accept(ctx context.Context, tenantID, from string, to, cc, bcc []string, replyTo, subject, text, html string) (string, error) {
	return a.AcceptSubmission(ctx, tenantID, from, nil, to, cc, bcc, replyTo, subject, text, html, nil)
}

// AcceptSubmission accepts a message submitted over SMTP. When
// envelopeRecipients is non-empty, delivery routes strictly to
// envelopeRecipients (RFC 5321 RCPT TO) while to/cc remain visible headers.
func (a *SubmissionAcceptor) AcceptSubmission(ctx context.Context, tenantID, from string, envelopeRecipients, to, cc, bcc []string, replyTo, subject, text, html string, attachments []mail.Attachment) (string, error) {
	var outAtt []outbound.Attachment
	if len(attachments) > 0 {
		outAtt = make([]outbound.Attachment, len(attachments))
		for i, att := range attachments {
			outAtt[i] = outbound.Attachment{
				Filename:    att.Filename,
				ContentType: att.ContentType,
				Content:     att.Content,
			}
		}
	}
	req := sendEmailRequest{
		From:               from,
		To:                 to,
		Cc:                 cc,
		Bcc:                bcc,
		ReplyTo:            replyTo,
		Subject:            subject,
		Text:               text,
		HTML:               html,
		envelopeRecipients: envelopeRecipients,
		attachments:        outAtt,
	}
	now := a.h.now()
	scheduledAt, verr := req.validate(now, a.h.recipientLimit())
	if verr != nil {
		return "", verr
	}
	resp, _, aerr := a.h.acceptOne(ctx, tenantID, req, "", now, scheduledAt)
	if aerr != nil {
		return "", aerr
	}
	return resp.ID, nil
}
