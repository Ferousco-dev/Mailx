package api

import (
	"encoding/json"
	"errors"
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

// planPeriod is how long one successful charge keeps a paid plan active.
const planPeriod = 30 * 24 * time.Hour

// maxWebhookBody bounds the Paystack webhook body read.
const maxWebhookBody = 1 << 20

type billingHandler struct {
	db  *database.DB
	cfg *BillingConfig
	now func() time.Time
	log *slog.Logger
}

// planLimitAPIError maps a database.ErrPlanLimit to the API error shape;
// nil for any other error. status 429 is used for volume limits (same shape
// as the existing abuse controls), 403 for capability/cap limits.
func planLimitAPIError(err error, volume bool) *httpx.APIError {
	if !errors.Is(err, database.ErrPlanLimit) {
		return nil
	}
	msg := err.Error()
	if i := strings.Index(msg, database.ErrPlanLimit.Error()); i >= 0 {
		msg = msg[i:] // drop internal wrapping prefixes
	}
	msg += "; upgrade your plan to continue"
	if volume {
		e := httpx.NewError(httpx.ErrRateLimited, "daily_send_limit_reached", msg)
		e.RetryAfter = secondsUntilUTCMidnight(time.Now().UTC())
		return e
	}
	return httpx.NewError(httpx.ErrForbidden, "plan_limit_reached", msg)
}

func secondsUntilUTCMidnight(now time.Time) int {
	next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	s := int(next.Sub(now).Seconds())
	if s < 1 {
		s = 1
	}
	return s
}

type checkoutRequest struct {
	TenantID string `json:"tenant_id"`
	Plan     string `json:"plan"`
}

// handleCheckout starts a Paystack checkout for an org owner.
func (h *billingHandler) handleCheckout(w http.ResponseWriter, r *http.Request) {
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
	if !billing.IsPaid(req.Plan) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_plan", `plan must be "plus" or "pro"`))
		return
	}
	isOwner, err := h.db.IsTenantOwner(r.Context(), req.TenantID, humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check organization ownership"))
		return
	}
	if !isOwner {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "not_org_owner", "only an organization owner can change the plan"))
		return
	}
	owner, err := h.db.GetHuman(r.Context(), humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load account"))
		return
	}
	res, err := h.cfg.Paystack.InitializeTransaction(r.Context(), owner.Email, billing.PlanFor(req.Plan),
		billing.Metadata{TenantID: req.TenantID, Plan: req.Plan}, h.cfg.CallbackURL)
	if err != nil {
		h.log.Error("billing_checkout_failed", "error", err.Error())
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "payment_provider_unavailable", "the payment provider could not start checkout; retry later"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"authorization_url": res.AuthorizationURL, "reference": res.Reference})
}

type subscriptionResponse struct {
	TenantID         string  `json:"tenant_id"`
	Plan             string  `json:"plan"`
	Status           string  `json:"status"`
	CurrentPeriodEnd *string `json:"current_period_end"`
	AutoRenew        bool    `json:"auto_renew"`
	CardOnFile       bool    `json:"card_on_file"`
}

// handleSubscription returns an org's plan to any of its members.
func (h *billingHandler) handleSubscription(w http.ResponseWriter, r *http.Request) {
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
	member, err := h.db.IsTenantMember(r.Context(), tenantID, humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check organization membership"))
		return
	}
	if !member {
		// Same answer for "no such org" and "not yours": no enumeration.
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "organization_not_found", "organization not found"))
		return
	}
	tp, err := h.db.GetTenantPlan(r.Context(), tenantID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load plan"))
		return
	}
	rs, err := h.db.GetRenewalSettings(r.Context(), tenantID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load plan"))
		return
	}
	resp := subscriptionResponse{TenantID: tenantID, Plan: tp.Plan, Status: tp.Status, AutoRenew: rs.AutoRenew, CardOnFile: rs.CardOnFile}
	if tp.CurrentPeriodEnd != nil {
		s := tp.CurrentPeriodEnd.UTC().Format(time.RFC3339)
		resp.CurrentPeriodEnd = &s
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// handleWebhook is Paystack's public callback. Security boundary: nothing is
// parsed or applied until x-paystack-signature verifies (HMAC-SHA512 of the
// raw body with the secret key); failures are 401. Replays are neutralized by
// billing_payments' primary key on the transaction reference. Anything
// Paystack need not retry (unknown events, signed-but-unusable payloads,
// replays) is answered 200; only our own storage failures are 5xx.
func (h *billingHandler) handleWebhook(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrPayloadTooLarge, "body_too_large", "webhook body is too large"))
		return
	}
	if err := h.cfg.Paystack.VerifySignature(raw, r.Header.Get("x-paystack-signature")); err != nil {
		h.log.Warn("billing_webhook_bad_signature")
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
		h.log.Info("billing_webhook_ignored", "event", ev.Event)
		ack("ignored")
		return
	}
	d := ev.Data
	plan := billing.PlanFor(d.Metadata.Plan)
	switch {
	case d.Reference == "", d.Metadata.TenantID == "", !billing.IsPaid(d.Metadata.Plan):
		h.log.Warn("billing_webhook_unusable", "reason", "missing reference/tenant/plan")
		ack("ignored")
		return
	case d.Status != "success", !strings.EqualFold(d.Currency, billing.Currency), d.Amount < plan.PriceUSDCents:
		h.log.Warn("billing_webhook_unusable", "reason", "status/currency/amount mismatch", "reference", d.Reference)
		ack("ignored")
		return
	}
	err = h.db.ApplyPlanPayment(r.Context(), database.Payment{
		Reference: d.Reference, TenantID: d.Metadata.TenantID, Plan: plan.ID,
		Amount: d.Amount, Currency: strings.ToUpper(d.Currency), CustomerCode: d.Customer.CustomerCode,
	}, planPeriod)
	switch {
	case errors.Is(err, database.ErrPaymentAlreadyApplied):
		h.log.Info("billing_webhook_replay", "reference", d.Reference)
		ack("already_applied")
	case errors.Is(err, database.ErrNotFound):
		h.log.Warn("billing_webhook_unknown_tenant", "reference", d.Reference)
		ack("ignored")
	case err != nil:
		h.log.Error("billing_webhook_apply_failed", "error", err.Error())
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to apply payment"))
	default:
		h.log.Info("billing_plan_applied", "tenant_id", d.Metadata.TenantID, "plan", plan.ID, "reference", d.Reference)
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
func (h *billingHandler) saveAuthorization(r *http.Request, ev billing.Event) {
	d := ev.Data
	if h.cfg.AuthBox == nil || !d.Authorization.Reusable || d.Authorization.AuthorizationCode == "" || d.Customer.Email == "" {
		return
	}
	ct, nonce, err := h.cfg.AuthBox.Encrypt([]byte(d.Authorization.AuthorizationCode), []byte(d.Metadata.TenantID))
	if err == nil {
		err = h.db.SaveRenewalAuthorization(r.Context(), d.Metadata.TenantID, ct, nonce, d.Customer.Email)
	}
	if err != nil {
		h.log.Error("billing_authorization_save_failed", "tenant_id", d.Metadata.TenantID, "error", err.Error())
		return
	}
	h.log.Info("billing_authorization_saved", "tenant_id", d.Metadata.TenantID)
}

type autoRenewRequest struct {
	TenantID  string `json:"tenant_id"`
	AutoRenew *bool  `json:"auto_renew"`
}

// handleAutoRenew lets an org OWNER opt in to (or out of) automatic renewal.
// It never charges and accepts no amount: renewal charges are made later by
// the Renewer at the server-side plan price, only after a reminder (DEC-237).
func (h *billingHandler) handleAutoRenew(w http.ResponseWriter, r *http.Request) {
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
	isOwner, err := h.db.IsTenantOwner(r.Context(), req.TenantID, humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check organization ownership"))
		return
	}
	if !isOwner {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "not_org_owner", "only an organization owner can change automatic renewal"))
		return
	}
	if *req.AutoRenew && h.cfg.AuthBox == nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "auto_renew_unavailable", "automatic renewal is not available on this deployment"))
		return
	}
	rs, err := h.db.SetAutoRenew(r.Context(), req.TenantID, *req.AutoRenew)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to update automatic renewal"))
		return
	}
	h.log.Info("billing_auto_renew_set", "tenant_id", req.TenantID, "auto_renew", rs.AutoRenew, "by_human_id", humanID)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"tenant_id": req.TenantID, "auto_renew": rs.AutoRenew, "card_on_file": rs.CardOnFile})
}
