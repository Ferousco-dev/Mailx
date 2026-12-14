package emails

import (
	"context"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"
	"github.com/Ferousco-dev/mailx/internal/suppression"
)

// checkRecipientsForAcceptance runs at POST /v1/emails, before signing and before
// anything is stored. It gives fast feedback and guarantees every accepted
// recipient has a suppression key: an address MailX cannot key could never be
// suppressed, so it is refused (422 invalid_recipient). If every recipient is
// suppressed nothing is stored (422 all_recipients_suppressed). Partially
// suppressed requests ARE accepted: the worker skips the suppressed recipients at
// delivery time and records that truthfully, and it re-checks anyway because a
// suppression can appear after acceptance. A failing lookup refuses the request
// (never "assume not suppressed").
//
// It returns the number of recipients that will actually be delivered (not
// suppressed): the recipient rate limit charges exactly that number, so a
// suppressed address costs the sender nothing.
func (h *EmailHandler) checkRecipientsForAcceptance(ctx context.Context, tenantID string, envelope []string, topicID string) (deliverable int, apiErr *httpx.APIError) {
	keys := make([]string, 0, len(envelope))
	for _, rcpt := range envelope {
		k, err := suppression.Normalize(rcpt)
		if err != nil {
			return 0, httpx.NewError(httpx.ErrValidation, "invalid_recipient", "every recipient must be a plain ASCII address such as person@example.com")
		}
		keys = append(keys, k)
	}
	suppressed, err := h.DB.SuppressedForTenant(ctx, tenantID, keys)
	if err != nil {
		return 0, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check recipient suppression")
	}
	if topicID != "" {
		topicUnsubs, terr := h.DB.TopicUnsubscribedForTenant(ctx, tenantID, topicID, keys)
		if terr != nil {
			return 0, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check topic unsubscribes")
		}
		for k := range topicUnsubs {
			suppressed[k] = true
		}
	}
	for _, k := range keys {
		if !suppressed[k] {
			deliverable++
		}
	}
	if deliverable > 0 {
		return deliverable, nil
	}
	return 0, httpx.NewError(httpx.ErrValidation, "all_recipients_suppressed", "every recipient is on this account's suppression list; nothing was sent")
}
