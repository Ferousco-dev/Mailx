package emails

import (
	"context"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/limits"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"
	"github.com/Ferousco-dev/mailx/internal/api/subscriptions"
	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/idempotency"
	"github.com/Ferousco-dev/mailx/internal/ratelimit"
)

// Send admission and idempotency-claim release for the email handler.

// admitSend applies the send-only controls after the request has passed every
// validation and (when an Idempotency-Key was supplied) owns its idempotency
// claim. Order is cheapest and least side-effecting first: the durable per-tenant
// queue cap, the global dispatch backpressure, and only then the recipient bucket,
// so a refusal by an earlier check never spends recipient tokens. It returns nil to
// proceed. On any refusal the caller must release the idempotency claim.
func (h *EmailHandler) admitSend(ctx context.Context, tenantID string, deliverable int) *httpx.APIError {
	// Plan daily volume (DEC-222) first: it is independent of abuse
	// controls and inert unless plan enforcement is enabled (DEC-221).
	if err := h.DB.CheckDailySendLimit(ctx, tenantID, deliverable); err != nil {
		if aerr := subscriptions.PlanLimitAPIError(err, true); aerr != nil {
			return aerr
		}
		return httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check the plan's daily limit")
	}
	a := h.Abuse
	if a == nil {
		return nil
	}
	p := a.Policy

	queued, err := h.DB.CountTenantQueued(ctx, tenantID, p.TenantMaxQueuedMessages)
	if err != nil {
		return httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check the account's queue")
	}
	if queued >= p.TenantMaxQueuedMessages {
		a.Metrics.AbuseDecision("tenant_queue", "limited")
		e := httpx.NewError(httpx.ErrRateLimited, "tenant_queue_full", "this account has too many undelivered messages; retry after they drain")
		e.RetryAfter = limits.CapacityRetryAfter
		return e
	}
	a.Metrics.AbuseDecision("tenant_queue", "allowed")

	pending, err := h.DB.CountPendingOutbox(ctx, p.MaxPendingDispatch)
	if err != nil {
		return httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check system capacity")
	}
	if pending >= p.MaxPendingDispatch {
		a.Metrics.AbuseDecision("backpressure", "limited")
		e := httpx.NewError(httpx.ErrTemporarilyUnavailable, "system_busy", "MailX is temporarily at capacity; retry later")
		e.RetryAfter = limits.CapacityRetryAfter
		return e
	}
	a.Metrics.AbuseDecision("backpressure", "allowed")

	dec, err := a.Limiter.Allow(ctx, ratelimit.Bucket{
		Key: a.Limiter.TenantRecipientKey(tenantID), Rate: p.TenantRecipientRate, Burst: p.TenantRecipientBurst, Cost: deliverable,
	})
	switch {
	case err != nil:
		a.Metrics.AbuseDecision("recipient", "unavailable")
		a.Logger().Error("rate_limiter_unavailable", "route_class", "send")
		e := httpx.NewError(httpx.ErrTemporarilyUnavailable, "rate_limiter_unavailable", "sending limits are temporarily unavailable; retry later")
		e.RetryAfter = limits.UnavailableRetryAfter
		return e
	case dec.Impossible:
		a.Metrics.AbuseDecision("recipient", "impossible")
		return httpx.NewError(httpx.ErrValidation, "too_many_recipients", "this message has more deliverable recipients than the account's sending burst allows")
	case !dec.Allowed:
		a.Metrics.AbuseDecision("recipient", "limited")
		e := httpx.NewError(httpx.ErrRateLimited, "recipient_rate_limited", "this account is sending to recipients faster than its limit; retry after the interval in Retry-After")
		e.RetryAfter = ratelimit.RetryAfterSeconds(dec.RetryAfter)
		return e
	}
	a.Metrics.AbuseDecision("recipient", "allowed")
	return nil
}

// releaseClaim gives back an idempotency claim this request took but did not use,
// so a request refused by an abuse control does not consume its key: the client
// retries the same key after Retry-After. It uses a fresh short context because
// the request context may already be canceled, and a failure only means the
// claim expires by its staleness window instead.
func (h *EmailHandler) releaseClaim(tenantID string, c *database.IdempotencyCompletion, claimedAt time.Time) {
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), 2*time.Second)
	defer cancel()
	if err := h.DB.ReleaseIdempotencyClaim(ctx, tenantID, idempotency.OperationEmailsCreate, c.IdempotencyKey, c.Fingerprint, claimedAt); err != nil {
		h.Abuse.Logger().Warn("idempotency_claim_release_failed")
	}
}
