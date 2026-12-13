package accounts

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/limits"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/humanauth"
)

// OAuth sign-in and TOTP MFA endpoints (v0.47 phase 3b, DEC-231..DEC-234).

func RegisterMFAAndOAuthRoutes(mux *http.ServeMux, ha *HumanAuthHandler, authenticated func(http.Handler) http.Handler, abuse *limits.AbuseControls) {
	mux.Handle("GET /v1/auth/oauth/{provider}/start", httpx.Chain(http.HandlerFunc(ha.handleOAuthStart), limits.AuthIPLimitMiddleware(abuse)))
	mux.Handle("GET /v1/auth/oauth/{provider}/callback", httpx.Chain(http.HandlerFunc(ha.handleOAuthCallback), limits.AuthIPLimitMiddleware(abuse)))
	mux.Handle("POST /v1/auth/mfa/verify", httpx.Chain(http.HandlerFunc(ha.handleMFAVerify), limits.MFAVerifyIPLimitMiddleware(abuse)))
	mux.Handle("POST /v1/auth/mfa/enroll", authenticated(http.HandlerFunc(ha.handleMFAEnroll)))
	mux.Handle("POST /v1/auth/mfa/confirm", authenticated(httpx.Chain(http.HandlerFunc(ha.handleMFAConfirm), limits.MFAVerifyIPLimitMiddleware(abuse))))
	mux.Handle("POST /v1/auth/mfa/disable", authenticated(httpx.Chain(http.HandlerFunc(ha.handleMFADisable), limits.MFAVerifyIPLimitMiddleware(abuse))))
}

// writeMFARequired writes the intermediate MFA state if err is
// *humanauth.MFARequiredError, reporting whether it did.
func writeMFARequired(w http.ResponseWriter, err error) bool {
	var mfa *humanauth.MFARequiredError
	if !errors.As(err, &mfa) {
		return false
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"mfa_required": true,
		"mfa_token":    mfa.ChallengeToken,
		"expires_at":   mfa.ExpiresAt.UTC().Format(time.RFC3339),
	})
	return true
}

func decodeHumanJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(dst); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "request body is not valid JSON"))
		return false
	}
	return true
}

func (h *HumanAuthHandler) handleOAuthStart(w http.ResponseWriter, r *http.Request) {
	// accept_terms=true comes from the sign-up page's Terms box; only then can
	// this sign-in create a new account (checked again at the callback).
	u, err := h.Svc.StartOAuth(r.Context(), r.PathValue("provider"), r.URL.Query().Get("accept_terms") == "true")
	if errors.Is(err, humanauth.ErrOAuthProviderNotConfigured) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "oauth_provider_not_configured", "this sign-in provider is not configured on this server"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "oauth_start_failed", "could not start sign-in"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"authorization_url": u})
}

// oauthCallbackRefererHosts is the browser's Referer host on a GENUINE
// callback arrival: the provider's own consent page redirects the browser
// here, so Referer (when the browser sends one at all) names the provider,
// never our own frontend. Defense-in-depth against login CSRF (RSK-046):
// the full fix needs client-side state binding that doesn't exist until a
// real frontend consumes this API, but a forged callback link (the
// practical delivery vector - a crafted URL in an email or on an
// attacker's page) arrives with either no Referer or the WRONG one, never
// this. A present-and-wrong Referer is rejected; an absent one is allowed,
// since browsers/extensions legitimately omit it and this is best-effort
// hardening, not the complete mitigation.
var oauthCallbackRefererHosts = map[string][]string{
	"google": {"accounts.google.com"},
	"github": {"github.com"},
}

func (h *HumanAuthHandler) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	if ref := r.Referer(); ref != "" {
		if u, err := url.Parse(ref); err == nil && u.Host != "" {
			ok := false
			for _, host := range oauthCallbackRefererHosts[provider] {
				if u.Host == host {
					ok = true
					break
				}
			}
			if !ok {
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_oauth_state", "sign-in state is missing, expired, or already used; start again"))
				return
			}
		}
	}
	q := r.URL.Query()
	code := q.Get("code")
	if q.Get("error") != "" {
		code = "" // consent denied: still consume the state, then report a provider error
	}
	session, err := h.Svc.CompleteOAuth(r.Context(), provider, code, q.Get("state"))
	if writeMFARequired(w, err) {
		return
	}
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, sessionResponseFrom(session))
	case errors.Is(err, humanauth.ErrInvalidCredentials):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_credentials", "invalid email or password"))
	case errors.Is(err, humanauth.ErrOAuthProviderNotConfigured):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "oauth_provider_not_configured", "this sign-in provider is not configured on this server"))
	case errors.Is(err, humanauth.ErrOAuthStateInvalid):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_oauth_state", "sign-in state is missing, expired, or already used; start again"))
	case errors.Is(err, humanauth.ErrOAuthProvider):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "oauth_provider_error", "the sign-in provider did not complete authentication"))
	case errors.Is(err, humanauth.ErrTermsNotAccepted):
		httpx.WriteError(w, r, termsNotAccepted())
	case errors.Is(err, humanauth.ErrOAuthAccountRequiresPasswordLogin):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "oauth_account_requires_password_login", "an account with this email already has a password; log in with it first to link this sign-in method"))
	default:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "oauth_callback_failed", "could not complete sign-in"))
	}
}

type mfaCodeRequest struct {
	MFAToken string `json:"mfa_token"`
	Code     string `json:"code"`
	Password string `json:"password"`
}

func (h *HumanAuthHandler) handleMFAVerify(w http.ResponseWriter, r *http.Request) {
	var req mfaCodeRequest
	if !decodeHumanJSON(w, r, &req) {
		return
	}
	if req.MFAToken == "" || req.Code == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "mfa_token and code are required"))
		return
	}
	session, err := h.Svc.VerifyMFA(r.Context(), req.MFAToken, req.Code)
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, sessionResponseFrom(session))
	case errors.Is(err, humanauth.ErrMFAChallengeInvalid):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_mfa", "MFA challenge is invalid or expired, or the code is incorrect"))
	case errors.Is(err, humanauth.ErrMFANotConfigured):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "mfa_not_configured", "authenticator codes cannot be checked on this server right now; use a backup code"))
	default:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "mfa_verify_failed", "could not verify MFA"))
	}
}

func (h *HumanAuthHandler) handleMFAEnroll(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing human session"))
		return
	}
	enr, err := h.Svc.EnrollMFA(r.Context(), humanID)
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"secret": enr.Secret, "otpauth_uri": enr.OTPAuthURI, "backup_codes": enr.BackupCodes})
	case errors.Is(err, humanauth.ErrMFANotConfigured):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "mfa_not_configured", "MFA is not configured on this server"))
	case errors.Is(err, humanauth.ErrMFAAlreadyEnabled):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "mfa_already_enabled", "MFA is already enabled; disable it first"))
	default:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "mfa_enroll_failed", "could not start MFA enrollment"))
	}
}

func (h *HumanAuthHandler) handleMFAConfirm(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing human session"))
		return
	}
	var req mfaCodeRequest
	if !decodeHumanJSON(w, r, &req) {
		return
	}
	err := h.Svc.ConfirmMFA(r.Context(), humanID, httpx.HumanSessionIDFromContext(r.Context()), req.Code)
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, map[string]bool{"mfa_enabled": true})
	case errors.Is(err, humanauth.ErrMFANotConfigured):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "mfa_not_configured", "MFA is not configured on this server"))
	case errors.Is(err, humanauth.ErrMFACodeInvalid):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_mfa_code", "the code is incorrect"))
	case errors.Is(err, humanauth.ErrMFANotPending), errors.Is(err, humanauth.ErrMFAAlreadyEnabled):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "mfa_not_pending", "no pending MFA enrollment; call /v1/auth/mfa/enroll first"))
	default:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "mfa_confirm_failed", "could not confirm MFA"))
	}
}

func (h *HumanAuthHandler) handleMFADisable(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing human session"))
		return
	}
	var req mfaCodeRequest
	if !decodeHumanJSON(w, r, &req) {
		return
	}
	err := h.Svc.DisableMFA(r.Context(), humanID, req.Password, req.Code)
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, map[string]bool{"mfa_enabled": false})
	case errors.Is(err, humanauth.ErrInvalidCredentials):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_credentials", "password is incorrect"))
	case errors.Is(err, humanauth.ErrMFACodeInvalid):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_mfa_code", "the code is incorrect"))
	case errors.Is(err, humanauth.ErrMFANotConfigured):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "mfa_not_configured", "MFA is not configured on this server"))
	default:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "mfa_disable_failed", "could not disable MFA"))
	}
}
