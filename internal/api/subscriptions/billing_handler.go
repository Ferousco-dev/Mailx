package subscriptions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/billing"
	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/secretbox"
)

// BillingConfig enables /v1/billing/* (v0.47 phase 2, Paystack). Nil — the
// self-hosted default when MAILX_PAYSTACK_SECRET_KEY is unset — leaves the
// routes unregistered. Plan ENFORCEMENT is switched separately and solely by
// database.DB.EnablePlanEnforcement (DEC-221), which cmd/mailx turns on
// exactly when it builds a non-nil BillingConfig.
type BillingConfig struct {
	Paystack    *billing.Paystack
	CallbackURL string
	// AuthBox encrypts saved Paystack card authorizations at rest
	// (MAILX_BILLING_MASTER_KEY). Nil disables auto-renewal entirely: no
	// authorization is stored and auto_renew cannot be turned on (DEC-236).
	AuthBox *secretbox.Box
}

// PlanPeriod is how long one successful charge keeps a paid plan active.
const PlanPeriod = 30 * 24 * time.Hour

// MaxWebhookBody bounds the Paystack webhook body read.
const MaxWebhookBody = 1 << 20

type BillingHandler struct {
	DB                   *database.DB
	Cfg                  *BillingConfig
	RequireEmailVerified bool
	Now                  func() time.Time
	Log                  *slog.Logger
}

// PlanLimitAPIError maps a database.ErrPlanLimit to the API error shape;
// nil for any other error. status 429 is used for volume limits (same shape
// as the existing abuse controls), 403 for capability/cap limits.
func PlanLimitAPIError(err error, volume bool) *httpx.APIError {
	if !errors.Is(err, database.ErrPlanLimit) {
		return nil
	}
	msg := err.Error()
	if i := strings.Index(msg, database.ErrPlanLimit.Error()); i >= 0 {
		msg = msg[i:] // drop internal wrapping prefixes
	}
	if !volume {
		msg += "; top up once to unlock pay as you go"
	}
	if volume {
		e := httpx.NewError(httpx.ErrRateLimited, "daily_send_limit_reached", msg)
		e.RetryAfter = SecondsUntilUTCMidnight(time.Now().UTC())
		return e
	}
	return httpx.NewError(httpx.ErrForbidden, "plan_limit_reached", msg)
}

func SecondsUntilUTCMidnight(now time.Time) int {
	next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	s := int(next.Sub(now).Seconds())
	if s < 1 {
		s = 1
	}
	return s
}

type checkoutRequest struct {
	TenantID    string `json:"tenant_id"`
	AmountCents int64  `json:"amount_cents"`
}

// HandleCheckout starts a Paystack checkout for an org owner to top up the
// org's email balance by amount_cents (DEC-259).
func (h *BillingHandler) HandleCheckout(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req checkoutRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "request body is not valid JSON"))
		return
	}
	if req.TenantID == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_tenant", "tenant_id is required"))
		return
	}
	if req.AmountCents < billing.MinTopUpCents || req.AmountCents > billing.MaxTopUpCents {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_amount",
			fmt.Sprintf("amount_cents must be between %d and %d", billing.MinTopUpCents, billing.MaxTopUpCents)))
		return
	}
	isOwner, err := h.DB.IsTenantOwner(r.Context(), req.TenantID, humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check organization ownership"))
		return
	}
	if !isOwner {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "not_org_owner", "only an organization owner can top up the balance"))
		return
	}
	owner, err := h.DB.GetHuman(r.Context(), humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load account"))
		return
	}
	if h.RequireEmailVerified && owner.EmailVerifiedAt == nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "email_not_verified", "confirm your email to continue"))
		return
	}
	res, err := h.Cfg.Paystack.InitializeTransaction(r.Context(), owner.Email, req.AmountCents,
		billing.Metadata{TenantID: req.TenantID, Plan: billing.PlanPayg}, h.Cfg.CallbackURL)
	if err != nil {
		h.Log.Error("billing_checkout_failed", "error", err.Error())
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "payment_provider_unavailable", "the payment provider could not start checkout; retry later"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"authorization_url": res.AuthorizationURL, "reference": res.Reference})
}

type SubscriptionResponse struct {
	TenantID         string  `json:"tenant_id"`
	Plan             string  `json:"plan"`
	Status           string  `json:"status"`
	CurrentPeriodEnd *string `json:"current_period_end"`
	AutoRenew        bool    `json:"auto_renew"`
	CardOnFile       bool    `json:"card_on_file"`
	CreditEmails     int64   `json:"credit_emails"`
	// AutoTopUp is the org's automatic top-up rule (DEC-285).
	AutoTopUp AutoTopUpJSON `json:"auto_topup"`
}

// AutoTopUpJSON is the wire shape of database.AutoTopUp. Amounts in US cents.
type AutoTopUpJSON struct {
	Enabled         bool  `json:"enabled"`
	BelowCents      int64 `json:"below_cents"`
	AmountCents     int64 `json:"amount_cents"`
	MonthlyCapCents int64 `json:"monthly_cap_cents"`
	SpentCents      int64 `json:"spent_cents"`
	// Available is false when this server can't save cards (no
	// MAILX_BILLING_MASTER_KEY), so it can never be turned on.
	Available bool `json:"available"`
}

func (h *BillingHandler) autoTopUpJSON(a database.AutoTopUp) AutoTopUpJSON {
	return AutoTopUpJSON{Enabled: a.Enabled, BelowCents: a.BelowCents, AmountCents: a.AmountCents,
		MonthlyCapCents: a.MonthlyCapCents, SpentCents: a.SpentCents, Available: h.Cfg.AuthBox != nil}
}

// HandleSubscription returns an org's plan to any of its members.
func (h *BillingHandler) HandleSubscription(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	tenantID := r.URL.Query().Get("tenant_id")
	if tenantID == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_tenant", "tenant_id query parameter is required"))
		return
	}
	member, err := h.DB.IsTenantMember(r.Context(), tenantID, humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check organization membership"))
		return
	}
	if !member {
		// Same answer for "no such org" and "not yours": no enumeration.
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "organization_not_found", "organization not found"))
		return
	}
	tp, err := h.DB.GetTenantPlan(r.Context(), tenantID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load plan"))
		return
	}
	rs, err := h.DB.GetRenewalSettings(r.Context(), tenantID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load plan"))
		return
	}
	at, err := h.DB.GetAutoTopUp(r.Context(), tenantID, h.Now())
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load plan"))
		return
	}
	resp := SubscriptionResponse{TenantID: tenantID, Plan: tp.Plan, Status: tp.Status, AutoRenew: rs.AutoRenew, CardOnFile: rs.CardOnFile, CreditEmails: tp.CreditEmails,
		AutoTopUp: h.autoTopUpJSON(at)}
	if tp.CurrentPeriodEnd != nil {
		s := tp.CurrentPeriodEnd.UTC().Format(time.RFC3339)
		resp.CurrentPeriodEnd = &s
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// HandleWebhook is Paystack's public callback. Security boundary: nothing is
// parsed or applied until x-paystack-signature verifies (HMAC-SHA512 of the
// raw body with the secret key); failures are 401. Replays are neutralized by
// billing_payments' primary key on the transaction reference. Anything
// Paystack need not retry (unknown events, signed-but-unusable payloads,
// replays) is answered 200; only our own storage failures are 5xx.
func (h *BillingHandler) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxWebhookBody))
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrPayloadTooLarge, "body_too_large", "webhook body is too large"))
		return
	}
	if err := h.Cfg.Paystack.VerifySignature(raw, r.Header.Get("x-paystack-signature")); err != nil {
		h.Log.Warn("billing_webhook_bad_signature")
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_signature", "webhook signature is invalid"))
		return
	}
	ev, err := billing.ParseEvent(raw)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_webhook", "webhook body is malformed"))
		return
	}
	ack := func(result string) { httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": result}) }
	if ev.Event != "charge.success" {
		h.Log.Info("billing_webhook_ignored", "event", ev.Event)
		ack("ignored")
		return
	}
	d := ev.Data
	if d.Metadata.Plan == billing.PlanPayg {
		h.applyTopUp(w, r, ev)
		return
	}
	plan := billing.PlanFor(d.Metadata.Plan)
	switch {
	case d.Reference == "", d.Metadata.TenantID == "", !billing.IsPaid(d.Metadata.Plan):
		h.Log.Warn("billing_webhook_unusable", "reason", "missing reference/tenant/plan")
		ack("ignored")
		return
	case d.Status != "success", !strings.EqualFold(d.Currency, billing.Currency), d.Amount < plan.PriceUSDCents:
		h.Log.Warn("billing_webhook_unusable", "reason", "status/currency/amount mismatch", "reference", d.Reference)
		ack("ignored")
		return
	}
	err = h.DB.ApplyPlanPayment(r.Context(), database.Payment{
		Reference: d.Reference, TenantID: d.Metadata.TenantID, Plan: plan.ID,
		Amount: d.Amount, Currency: strings.ToUpper(d.Currency), CustomerCode: d.Customer.CustomerCode,
	}, PlanPeriod)
	switch {
	case errors.Is(err, database.ErrPaymentAlreadyApplied):
		h.Log.Info("billing_webhook_replay", "reference", d.Reference)
		ack("already_applied")
	case errors.Is(err, database.ErrNotFound):
		h.Log.Warn("billing_webhook_unknown_tenant", "reference", d.Reference)
		ack("ignored")
	case err != nil:
		h.Log.Error("billing_webhook_apply_failed", "error", err.Error())
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to apply payment"))
	default:
		h.Log.Info("billing_plan_applied", "tenant_id", d.Metadata.TenantID, "plan", plan.ID, "reference", d.Reference)
		h.saveAuthorization(r, ev)
		ack("applied")
	}
}

// applyTopUp credits a verified top-up. The credits come from the amount
// Paystack says was paid, never from anything the client sent.
func (h *BillingHandler) applyTopUp(w http.ResponseWriter, r *http.Request, ev billing.Event) {
	ack := func(result string) { httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": result}) }
	d := ev.Data
	switch {
	case d.Reference == "", d.Metadata.TenantID == "":
		h.Log.Warn("billing_webhook_unusable", "reason", "missing reference/tenant")
		ack("ignored")
		return
	case d.Status != "success", !strings.EqualFold(d.Currency, billing.Currency),
		d.Amount < billing.MinTopUpCents, d.Amount > billing.MaxTopUpCents:
		h.Log.Warn("billing_webhook_unusable", "reason", "status/currency/amount mismatch", "reference", d.Reference)
		ack("ignored")
		return
	}
	err := h.DB.ApplyTopUp(r.Context(), database.TopUp{
		Reference: d.Reference, TenantID: d.Metadata.TenantID, AmountCents: d.Amount,
		Currency: strings.ToUpper(d.Currency), CustomerCode: d.Customer.CustomerCode,
	})
	switch {
	case errors.Is(err, database.ErrPaymentAlreadyApplied):
		h.Log.Info("billing_webhook_replay", "reference", d.Reference)
		ack("already_applied")
	case errors.Is(err, database.ErrNotFound):
		h.Log.Warn("billing_webhook_unknown_tenant", "reference", d.Reference)
		ack("ignored")
	case err != nil:
		h.Log.Error("billing_webhook_apply_failed", "error", err.Error())
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to apply payment"))
	default:
		h.Log.Info("billing_topup_applied", "tenant_id", d.Metadata.TenantID, "amount_cents", d.Amount, "reference", d.Reference)
		h.saveAuthorization(r, ev)
		ack("applied")
	}
}

// saveAuthorization stores a reusable card authorization from a verified,
// just-applied charge.success, encrypted and bound to the tenant id. It is
// only a capability: no charge is ever made unless the owner has turned
// auto_renew on (DEC-236). Failures are logged, never surfaced to Paystack
// (the payment itself is already applied; a retry would only be a replay).
// The authorization code itself is never logged.
func (h *BillingHandler) saveAuthorization(r *http.Request, ev billing.Event) {
	d := ev.Data
	if h.Cfg.AuthBox == nil || !d.Authorization.Reusable || d.Authorization.AuthorizationCode == "" || d.Customer.Email == "" {
		return
	}
	ct, nonce, err := h.Cfg.AuthBox.Encrypt([]byte(d.Authorization.AuthorizationCode), []byte(d.Metadata.TenantID))
	if err == nil {
		err = h.DB.SaveRenewalAuthorization(r.Context(), d.Metadata.TenantID, ct, nonce, d.Customer.Email)
	}
	if err != nil {
		h.Log.Error("billing_authorization_save_failed", "tenant_id", d.Metadata.TenantID, "error", err.Error())
		return
	}
	h.Log.Info("billing_authorization_saved", "tenant_id", d.Metadata.TenantID)
}

type autoRenewRequest struct {
	TenantID  string `json:"tenant_id"`
	AutoRenew *bool  `json:"auto_renew"`
}

// HandleAutoRenew lets an org OWNER opt in to (or out of) automatic renewal.
// It never charges and accepts no amount: renewal charges are made later by
// the Renewer at the server-side plan price, only after a reminder (DEC-237).
func (h *BillingHandler) HandleAutoRenew(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req autoRenewRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "request body is not valid JSON"))
		return
	}
	if req.TenantID == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_tenant", "tenant_id is required"))
		return
	}
	if req.AutoRenew == nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_auto_renew", "auto_renew (boolean) is required"))
		return
	}
	isOwner, err := h.DB.IsTenantOwner(r.Context(), req.TenantID, humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check organization ownership"))
		return
	}
	if !isOwner {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "not_org_owner", "only an organization owner can change automatic renewal"))
		return
	}
	if *req.AutoRenew && h.Cfg.AuthBox == nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "auto_renew_unavailable", "automatic renewal is not available on this deployment"))
		return
	}
	rs, err := h.DB.SetAutoRenew(r.Context(), req.TenantID, *req.AutoRenew)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to update automatic renewal"))
		return
	}
	h.Log.Info("billing_auto_renew_set", "tenant_id", req.TenantID, "auto_renew", rs.AutoRenew, "by_human_id", humanID)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"tenant_id": req.TenantID, "auto_renew": rs.AutoRenew, "card_on_file": rs.CardOnFile})
}

type autoTopUpRequest struct {
	TenantID        string `json:"tenant_id"`
	Enabled         *bool  `json:"enabled"`
	BelowCents      int64  `json:"below_cents"`
	AmountCents     int64  `json:"amount_cents"`
	MonthlyCapCents int64  `json:"monthly_cap_cents"`
}

// HandleAutoTopUp lets an org OWNER set automatic top-up (DEC-285). It never
// charges: the background pass does, later, with the saved amount. Off by
// default; turning it on needs pay as you go and a saved card.
func (h *BillingHandler) HandleAutoTopUp(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req autoTopUpRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "request body is not valid JSON"))
		return
	}
	if req.TenantID == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_tenant", "tenant_id is required"))
		return
	}
	if req.Enabled == nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_auto_topup", "enabled (boolean) is required"))
		return
	}
	isOwner, err := h.DB.IsTenantOwner(r.Context(), req.TenantID, humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check organization ownership"))
		return
	}
	if !isOwner {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "not_org_owner", "only an organization owner can change automatic top-up"))
		return
	}
	if *req.Enabled {
		owner, err := h.DB.GetHuman(r.Context(), humanID)
		if err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load account"))
			return
		}
		if h.RequireEmailVerified && owner.EmailVerifiedAt == nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "email_not_verified", "confirm your email to continue"))
			return
		}
		if h.Cfg.AuthBox == nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "auto_topup_unavailable", "automatic top-up is not available on this server"))
			return
		}
	}
	at, err := h.DB.SetAutoTopUp(r.Context(), req.TenantID, *req.Enabled, req.BelowCents, req.AmountCents, req.MonthlyCapCents, h.Now())
	switch {
	case errors.Is(err, database.ErrAutoTopUpInvalid):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_auto_topup",
			"below_cents must be $1 to $500 and less than amount_cents; amount_cents $10 to $1,000; monthly_cap_cents at least amount_cents and at most $5,000"))
		return
	case errors.Is(err, database.ErrAutoTopUpNoCard):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "no_saved_card", "add emails once by card first, then turn on automatic top-up"))
		return
	case errors.Is(err, database.ErrNotFound):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "organization_not_found", "organization not found"))
		return
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to update automatic top-up"))
		return
	}
	h.Log.Info("billing_auto_topup_set", "tenant_id", req.TenantID, "enabled", at.Enabled, "below_cents", at.BelowCents,
		"amount_cents", at.AmountCents, "monthly_cap_cents", at.MonthlyCapCents, "by_human_id", humanID)
	httpx.WriteJSON(w, http.StatusOK, h.autoTopUpJSON(at))
}
