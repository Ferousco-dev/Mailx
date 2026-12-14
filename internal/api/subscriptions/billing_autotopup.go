package subscriptions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/billing"
	"github.com/Ferousco-dev/mailx/internal/database"
)

// RunAutoTopUps runs one automatic top-up pass at now (DEC-285): verify
// charges whose outcome is unknown, then charge every tenant whose balance
// fell below its trigger. It reuses the Renewer's dependencies; with no
// mailer or no AuthBox it does nothing (every charge is followed by an
// email, and a card can only be read with the box).
func (r *Renewer) RunAutoTopUps(ctx context.Context, now time.Time) {
	if r.mailer == nil || r.cfg.AuthBox == nil {
		return
	}
	pending, err := r.db.PendingTopUpAttempts(ctx, now.Add(-billing.RenewalReconcileAfter))
	if err != nil {
		r.log.Warn("billing_topup_pending_failed", "error", err.Error())
	}
	for i := range pending {
		c := &pending[i]
		res, err := r.cfg.Paystack.VerifyTransaction(ctx, c.Reference)
		if err != nil {
			r.log.Warn("billing_topup_verify_error", "tenant_id", c.TenantID, "reference", c.Reference, "error", err.Error())
		}
		r.settleTopUp(ctx, c, res, now)
	}
	ids, err := r.db.AutoTopUpCandidates(ctx)
	if err != nil {
		r.log.Warn("billing_topup_candidates_failed", "error", err.Error())
		return
	}
	for _, id := range ids {
		r.topUpOne(ctx, id, now)
	}
}

func (r *Renewer) topUpOne(ctx context.Context, tenantID string, now time.Time) {
	c, err := r.db.ClaimAutoTopUp(ctx, tenantID, now)
	if err != nil {
		r.log.Warn("billing_topup_claim_failed", "tenant_id", tenantID, "error", err.Error())
		return
	}
	if c == nil {
		return
	}
	authCode, err := r.cfg.AuthBox.Decrypt(c.AuthCiphertext, c.AuthNonce, []byte(c.TenantID))
	if err != nil {
		// Nothing reached Paystack: a definite failure.
		r.log.Error("billing_topup_auth_decrypt_failed", "tenant_id", c.TenantID, "reference", c.Reference)
		r.settleTopUp(ctx, c, billing.ChargeResult{Outcome: billing.ChargeFailed, Reason: "your saved card could not be read"}, now)
		return
	}
	r.log.Info("billing_topup_attempt", "tenant_id", c.TenantID, "reference", c.Reference, "amount", c.Amount)
	res, err := r.cfg.Paystack.ChargeTopUp(ctx, c.Email, string(authCode), c.Amount, c.Reference,
		billing.Metadata{TenantID: c.TenantID, Plan: billing.PlanPayg})
	if err != nil {
		r.log.Warn("billing_topup_charge_error", "tenant_id", c.TenantID, "reference", c.Reference, "error", err.Error())
	}
	r.settleTopUp(ctx, c, res, now)
}

// settleTopUp applies a charge result. Unknown outcomes stay pending, which
// blocks every further top-up for the tenant until verified.
func (r *Renewer) settleTopUp(ctx context.Context, c *database.TopUpClaim, res billing.ChargeResult, now time.Time) {
	logA := []any{"tenant_id", c.TenantID, "reference", c.Reference, "amount", c.Amount}
	switch res.Outcome {
	case billing.ChargeUnknown:
		r.log.Warn("billing_topup_outcome_unknown", logA...)
	case billing.ChargeSucceeded:
		if res.Amount != c.Amount || !strings.EqualFold(res.Currency, billing.Currency) {
			// Money moved but not what we asked for: never apply, never
			// retry. Stays pending (blocks further charges) for the operator.
			r.log.Error("billing_topup_amount_mismatch", append(logA, "paid_amount", res.Amount, "paid_currency", res.Currency)...)
			return
		}
		err := r.db.ApplyTopUp(ctx, database.TopUp{Reference: c.Reference, TenantID: c.TenantID, AmountCents: res.Amount, Currency: billing.Currency})
		if err != nil && !errors.Is(err, database.ErrPaymentAlreadyApplied) {
			// Leave pending: the next pass verifies and applies (idempotent).
			r.log.Error("billing_topup_apply_failed", append(logA, "error", err.Error())...)
			return
		}
		if ok, ferr := r.db.FinishTopUpAttempt(ctx, c.Reference, true, "", now); ferr != nil || !ok {
			r.log.Warn("billing_topup_finish_failed", logA...)
			return
		}
		r.log.Info("billing_topup_succeeded", append(logA, "already_applied", err != nil)...)
		r.email(ctx, c.TenantID, "MailX topped up your balance",
			fmt.Sprintf("Your balance for %q ran low, so we charged %s (USD) to your saved card and added %d emails.\n\n"+
				"You can change or turn off automatic top-up in Plan and billing.\n\nPayment reference: %s\n",
				c.TenantName, usd(c.Amount), billing.CreditsFor(c.Amount), c.Reference))
	case billing.ChargeFailed:
		reason := strings.TrimSpace(res.Reason)
		if reason == "" {
			reason = "the payment was declined"
		}
		ok, err := r.db.FinishTopUpAttempt(ctx, c.Reference, false, reason, now)
		if err != nil || !ok {
			r.log.Warn("billing_topup_finish_failed", logA...)
			return
		}
		r.log.Warn("billing_topup_failed", append(logA, "reason", reason)...)
		r.email(ctx, c.TenantID, "Automatic top-up failed and is now off",
			fmt.Sprintf("We couldn't charge your saved card %s (USD) to top up %q.\n\nReason from the payment provider: %s\n\n"+
				"We turned automatic top-up off so we don't try again. Add emails by hand or turn it back on in Plan and billing.\n",
				usd(c.Amount), c.TenantName, reason))
	}
}
