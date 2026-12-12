package emails

import (
	"context"

	"github.com/Ferousco-dev/mailx/internal/api/limits"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/dkim"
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
	req := sendEmailRequest{From: from, To: to, Cc: cc, Bcc: bcc, ReplyTo: replyTo, Subject: subject, Text: text, HTML: html}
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
