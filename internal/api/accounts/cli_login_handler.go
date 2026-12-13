package accounts

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"
	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/database"
)

// CLILoginHandler serves browser login for the CLI (DEC-260), the OAuth
// device flow (RFC 8628). The person never sees or copies a key: the CLI
// starts a login, the person approves it in the browser while signed in, and
// the CLI collects a freshly minted key for the approved organization. The
// key is minted at collection time and returned once, so it is never stored
// in the login row and never reaches the browser.
type CLILoginHandler struct {
	DB   *database.DB
	Keys APIKeyManager
	// DashboardURL is the web app's address; the approval page is /cli there.
	DashboardURL string
	Now          func() time.Time
	// RequireVerifiedEmail: see DashboardHandler (DEC-265).
	RequireVerifiedEmail bool
}

// CLIKeyScopes are what a key made by `mailx login` can do: everything a
// developer does from the terminal, nothing marketing-only.
var CLIKeyScopes = []string{
	string(auth.ScopeEmailsSend), string(auth.ScopeEmailsRead),
	string(auth.ScopeDomainsRead), string(auth.ScopeDomainsWrite),
	string(auth.ScopeWebhooksRead), string(auth.ScopeWebhooksWrite),
	string(auth.ScopeSuppressionsRead), string(auth.ScopeSuppressionsWrite),
	string(auth.ScopeTemplatesRead), string(auth.ScopeTemplatesWrite),
	string(auth.ScopeAnalyticsRead),
}

func (h *CLILoginHandler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now().UTC()
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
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

type cliLoginStartResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURL string `json:"verification_url"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// HandleStart is POST /v1/cli/login (public, IP rate limited).
func (h *CLILoginHandler) HandleStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientName string `json:"client_name"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	l, err := h.DB.CreateCLILogin(r.Context(), req.ClientName, h.now())
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to start login"))
		return
	}
	code := database.FormatUserCode(l.UserCode)
	verify := strings.TrimRight(h.DashboardURL, "/") + "/cli?code=" + url.QueryEscape(code)
	httpx.WriteJSON(w, http.StatusCreated, cliLoginStartResponse{
		DeviceCode: l.DeviceCode, UserCode: code, VerificationURL: verify,
		ExpiresIn: int(database.CLILoginTTL.Seconds()), Interval: int(database.CLILoginPollInterval.Seconds()),
	})
}

type cliLoginTokenResponse struct {
	APIKey     string `json:"api_key"`
	TenantID   string `json:"tenant_id"`
	TenantName string `json:"tenant_name"`
}

// HandleToken is POST /v1/cli/login/token (public, IP rate limited): the
// CLI's poll. Error codes follow RFC 8628: authorization_pending,
// slow_down, access_denied, expired_token.
func (h *CLILoginHandler) HandleToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceCode string `json:"device_code"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.DeviceCode == "" || len(req.DeviceCode) > 128 {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "expired_token", "this login is unknown or has expired; run mailx login again"))
		return
	}
	tenantID, humanID, client, err := h.DB.ClaimCLILogin(r.Context(), req.DeviceCode, h.now())
	switch {
	case errors.Is(err, database.ErrCLILoginPending):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "authorization_pending", "waiting for approval in the browser"))
		return
	case errors.Is(err, database.ErrCLILoginSlowDown):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "slow_down", "polling too fast; wait longer between checks"))
		return
	case errors.Is(err, database.ErrCLILoginDenied):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "access_denied", "the login was denied in the browser"))
		return
	case errors.Is(err, database.ErrCLILoginExpired):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "expired_token", "this login is unknown or has expired; run mailx login again"))
		return
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check the login"))
		return
	}
	if humanID != "" {
		// Re-check org ownership at mint time: an owner removed after
		// approving the login must not still mint a CLI API key (Audit M6).
		isOwner, err := h.DB.IsTenantOwner(r.Context(), tenantID, humanID)
		if err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check organization ownership"))
			return
		}
		if !isOwner {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "access_denied", "the approving account is no longer an organization owner"))
			return
		}
	}
	tenant, err := h.DB.GetTenant(r.Context(), tenantID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load the organization"))
		return
	}
	var gen auth.Generated
	if hc, ok := h.Keys.(humanKeyCreator); ok && humanID != "" {
		gen, _, err = hc.CreateByHuman(r.Context(), tenantID, humanID, "CLI on "+client, CLIKeyScopes, nil)
	} else {
		gen, _, err = h.Keys.Create(r.Context(), tenantID, "CLI on "+client, CLIKeyScopes, nil)
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to create the CLI key; run mailx login again"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, cliLoginTokenResponse{APIKey: gen.Raw, TenantID: tenantID, TenantName: tenant.Name})
}

type cliLoginView struct {
	UserCode   string `json:"user_code"`
	ClientName string `json:"client_name"`
	ExpiresAt  string `json:"expires_at"`
}

// HandleLogout is POST /v1/cli/logout (API-key authenticated): revokes the
// calling API key itself so `mailx logout` invalidates the server credential
// immediately instead of only deleting local config (Audit M6).
func (h *CLILoginHandler) HandleLogout(w http.ResponseWriter, r *http.Request) {
	keyID := httpx.APIKeyIDFromContext(r.Context())
	if keyID == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_api_key", "missing or invalid API key"))
		return
	}
	if err := h.DB.RevokeAPIKey(r.Context(), keyID); err != nil && !errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to revoke API key"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// HandleGet is GET /v1/cli/login/{code} (human JWT): what the approval page
// shows. Unknown, used and expired codes all answer 404.
func (h *CLILoginHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	if _, ok := httpx.HumanIDFromContext(r.Context()); !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	l, err := h.DB.GetPendingCLILogin(r.Context(), r.PathValue("code"), h.now())
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "login_not_found", "this code is unknown or has expired; run mailx login again"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load the login"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, cliLoginView{
		UserCode: database.FormatUserCode(l.UserCode), ClientName: l.ClientName, ExpiresAt: l.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

// HandleApprove is POST /v1/cli/login/{code}/approve (human JWT), body
// {tenant_id}. Only an owner may approve, because approving mints an API
// key, which only owners can do (DEC-241).
func (h *CLILoginHandler) HandleApprove(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	var req struct {
		TenantID string `json:"tenant_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.TenantID == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_tenant", "tenant_id is required"))
		return
	}
	member, err := h.DB.IsTenantMember(r.Context(), req.TenantID, humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check organization membership"))
		return
	}
	if !member {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "organization_not_found", "organization not found"))
		return
	}
	role, verified, err := h.DB.DashboardAccess(r.Context(), req.TenantID, humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check organization ownership"))
		return
	}
	if role != "owner" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "not_org_owner", "only an organization owner can sign in the CLI"))
		return
	}
	if !verified && h.RequireVerifiedEmail { // the CLI gets an API key, so the email must be confirmed (DEC-265)
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "email_not_verified", "confirm your email to continue"))
		return
	}
	err = h.DB.ApproveCLILogin(r.Context(), r.PathValue("code"), req.TenantID, humanID, h.now())
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "login_not_found", "this code is unknown or has expired; run mailx login again"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to approve the login"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "approved"})
}

// HandleDeny is POST /v1/cli/login/{code}/deny (human JWT).
func (h *CLILoginHandler) HandleDeny(w http.ResponseWriter, r *http.Request) {
	if _, ok := httpx.HumanIDFromContext(r.Context()); !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	err := h.DB.DenyCLILogin(r.Context(), r.PathValue("code"), h.now())
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "login_not_found", "this code is unknown or has expired"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to deny the login"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "denied"})
}
