package accounts

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	stdmail "net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ferousco-dev/mailx/internal/api/subscriptions"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/humanauth"
)

// HumanAuthHandler serves /v1/auth/* and /v1/orgs — human/browser session
// endpoints. Deliberately separate from every existing handler in this
// package: those are all authenticated (or not) via the API-key
// authService/requireScope path; this handler has its own JWT-based
// middleware (see humanAuthMiddleware below) and must never be reachable
// through requireScope, nor vice versa.
type HumanAuthHandler struct {
	Svc *humanauth.Service
}

type humanResource struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Email       string  `json:"email"`
	LastLoginAt *string `json:"last_login_at"`
}

type sessionResponse struct {
	Human        humanResource `json:"human"`
	AccessToken  string        `json:"access_token"`
	RefreshToken string        `json:"refresh_token"`
}

func sessionResponseFrom(s humanauth.Session) sessionResponse {
	var lastLogin *string
	if s.Human.LastLoginAt != nil {
		formatted := s.Human.LastLoginAt.Format(time.RFC3339)
		lastLogin = &formatted
	}
	return sessionResponse{
		Human:        humanResource{ID: s.Human.ID, Name: s.Human.Name, Email: s.Human.Email, LastLoginAt: lastLogin},
		AccessToken:  s.AccessToken,
		RefreshToken: s.RefreshToken,
	}
}

type signupRequest struct {
	Name        string `json:"name"`
	Email       string `json:"email"`
	Password    string `json:"password"`
	AcceptTerms bool   `json:"accept_terms"`
}

// passwordProblem maps the password rule's errors to the words the web forms
// use (web/src/lib/password.ts); nil for any other error.
func passwordProblem(err error) *httpx.APIError {
	switch {
	case errors.Is(err, humanauth.ErrWeakPassword):
		return httpx.NewError(httpx.ErrValidation, "weak_password", "Use 8+ characters with a capital, a number and a symbol.")
	case errors.Is(err, humanauth.ErrPasswordTooLong):
		return httpx.NewError(httpx.ErrValidation, "password_too_long", "Use 72 characters or fewer.")
	}
	return nil
}

// invalidEmail uses the same words as the web forms (web/src/lib/email.ts).
func invalidEmail() *httpx.APIError {
	return httpx.NewError(httpx.ErrValidation, "invalid_email", "Enter an email address like you@example.com.")
}

// termsNotAccepted is the one refusal for every way of creating an account
// (sign-up, GitHub, invite) without the Terms and Privacy policy accepted.
func termsNotAccepted() *httpx.APIError {
	return httpx.NewError(httpx.ErrValidation, "terms_not_accepted", "To create an account, agree to the Terms of service and Privacy policy on the sign-up page.")
}

func (h *HumanAuthHandler) HandleSignup(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req signupRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "request body is not valid JSON"))
		return
	}
	if !req.AcceptTerms {
		httpx.WriteError(w, r, termsNotAccepted())
		return
	}
	session, err := h.Svc.SignUp(r.Context(), req.Name, req.Email, req.Password)
	if err != nil {
		if errors.Is(err, humanauth.ErrEmailTaken) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "email_taken", "an account with this email already exists"))
			return
		}
		if errors.Is(err, humanauth.ErrInvalidEmail) {
			httpx.WriteError(w, r, invalidEmail())
			return
		}
		if perr := passwordProblem(err); perr != nil {
			httpx.WriteError(w, r, perr)
			return
		}
		if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Email) == "" {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_signup", "name and email are required"))
			return
		}
		if nameTooLong(req.Name) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_signup", "name must be at most 200 characters"))
			return
		}
		slog.Default().Error("signup_failed", "error", err.Error())
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "could not create account"))
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, sessionResponseFrom(session))
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Remember bool   `json:"remember"`
}

func (h *HumanAuthHandler) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req loginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "request body is not valid JSON"))
		return
	}
	session, err := h.Svc.Login(r.Context(), req.Email, req.Password)
	if writeMFARequired(w, err) {
		return
	}
	if err != nil {
		// Login intentionally returns the SAME error for "no such email"
		// and "wrong password" — see humanauth.Service.Login's doc.
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_credentials", "invalid email or password"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sessionResponseFrom(session))
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

func (h *HumanAuthHandler) HandleRefresh(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req refreshRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil || req.RefreshToken == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "refresh_token is required"))
		return
	}
	session, err := h.Svc.Refresh(r.Context(), req.RefreshToken)
	if errors.Is(err, humanauth.ErrRefreshTokenInvalid) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_refresh_token", "refresh token is invalid, expired, or revoked"))
		return
	}
	if err != nil { // lookup failed: keep the client's token, it may still be good
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "authentication_unavailable", "authentication is temporarily unavailable"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sessionResponseFrom(session))
}

func (h *HumanAuthHandler) HandleLogout(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req refreshRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil || req.RefreshToken == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "refresh_token is required"))
		return
	}
	if err := h.Svc.Logout(r.Context(), req.RefreshToken); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "logout_failed", "could not log out"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type forgotPasswordRequest struct {
	Email string `json:"email"`
}

// HandleForgotPassword ALWAYS responds with the same generic message,
// whatever humanauth.Service.ForgotPassword actually did internally
// (found-and-emailed, not-found, or even a mailer/DB failure) — the
// response must never let a caller distinguish "this email has an
// account" from "it doesn't", the same anti-enumeration posture Login
// already uses. A genuine internal error is logged, never surfaced.
func (h *HumanAuthHandler) HandleForgotPassword(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req forgotPasswordRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil || req.Email == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "email is required"))
		return
	}
	if err := h.Svc.ForgotPassword(r.Context(), req.Email); err != nil {
		slog.Default().Error("forgot_password_failed", "error", err.Error())
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"message": "if an account exists for that email, a password reset link has been sent"})
}

type resetPasswordRequest struct {
	Token           string `json:"token"`
	NewPassword     string `json:"new_password"`
	ConfirmPassword string `json:"confirm_password"`
}

func (h *HumanAuthHandler) HandleResetPassword(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req resetPasswordRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "request body is not valid JSON"))
		return
	}
	if req.Token == "" || req.NewPassword == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_reset", "token and new_password are required"))
		return
	}
	// A client-side mismatch check is the primary UX guard; this is
	// defense in depth against a client bug, not the only check.
	if req.ConfirmPassword != "" && req.ConfirmPassword != req.NewPassword {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "password_mismatch", "new_password and confirm_password do not match"))
		return
	}
	if err := h.Svc.ResetPassword(r.Context(), req.Token, req.NewPassword); err != nil {
		if errors.Is(err, humanauth.ErrInvalidCredentials) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_credentials", "invalid email or password"))
			return
		}
		if errors.Is(err, humanauth.ErrPasswordResetTokenInvalid) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_reset_token", "this reset link is invalid or has expired"))
			return
		}
		if perr := passwordProblem(err); perr != nil {
			httpx.WriteError(w, r, perr)
			return
		}
		slog.Default().Error("reset_password_failed", "error", err.Error())
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "could not reset password"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"message": "password updated; all other sessions have been signed out"})
}

type verifyEmailRequest struct {
	Token string `json:"token"`
}

// HandleVerifyEmail is public: the link may be opened on a device with no
// session. Every token failure collapses to one generic error.
func (h *HumanAuthHandler) HandleVerifyEmail(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req verifyEmailRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil || req.Token == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "token is required"))
		return
	}
	if err := h.Svc.VerifyEmail(r.Context(), req.Token); err != nil {
		if errors.Is(err, humanauth.ErrEmailVerificationTokenInvalid) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_verification_token", "this verification link is invalid or has expired"))
			return
		}
		slog.Default().Error("verify_email_failed", "error", err.Error())
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "could not verify email"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"message": "email verified"})
}

// HandleResendVerification ALWAYS responds with the same generic message
// (unknown, already verified, sent, or internal failure) - same
// anti-enumeration posture as handleForgotPassword.
func (h *HumanAuthHandler) HandleResendVerification(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req forgotPasswordRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil || req.Email == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "email is required"))
		return
	}
	if err := h.Svc.ResendVerification(r.Context(), req.Email); err != nil {
		slog.Default().Error("resend_verification_failed", "error", err.Error())
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"message": "if an unverified account exists for that email, a verification link has been sent"})
}

type createOrgRequest struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type orgResource struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

func orgResourceFrom(t database.Tenant) orgResource {
	return orgResource{ID: t.ID, Name: t.Name, CreatedAt: t.CreatedAt}
}

func (h *HumanAuthHandler) HandleCreateOrg(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req createOrgRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "request body is not valid JSON"))
		return
	}
	tenant, err := h.Svc.CreateOrganization(r.Context(), humanID, req.Name, req.Slug)
	if err != nil {
		if errors.Is(err, humanauth.ErrEmailNotVerified) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "email_not_verified", "confirm your email to continue"))
			return
		}
		if strings.TrimSpace(req.Name) == "" {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_organization", "organization name is required"))
			return
		}
		slog.Default().Error("create_org_failed", "error", err.Error())
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "could not create organization"))
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, orgResourceFrom(tenant))
}

func (h *HumanAuthHandler) HandleListOrgs(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	tenants, err := h.Svc.ListOrganizationsForHuman(r.Context(), humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "list_organizations_failed", "could not list organizations"))
		return
	}
	out := make([]orgResource, 0, len(tenants))
	for _, t := range tenants {
		out = append(out, orgResourceFrom(t))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
}

type inviteRequest struct {
	Email string `json:"email"`
}

// HandleCreateInvite sends an org invitation. Owner-only: the org ID comes
// from the path, the inviter's identity from the JWT (never trust a
// client-supplied "am I the owner" claim). humanauth.Service.InviteToOrganization
// itself re-checks tenant_members before doing anything, so this handler's
// job is only request parsing and error-shape translation.
func (h *HumanAuthHandler) HandleCreateInvite(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	tenantID := r.PathValue("id")
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req inviteRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil || req.Email == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "email is required"))
		return
	}
	// Validate BEFORE it ever reaches the database: an address with, say,
	// internal whitespace would otherwise trip the invitation table's own
	// constraint and surface a raw PostgreSQL error to the caller instead
	// of a useful validation response (Greptile P2, PR #23).
	if _, err := stdmail.ParseAddress(req.Email); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_email", "email is not a valid address"))
		return
	}
	if err := h.Svc.InviteToOrganization(r.Context(), humanID, tenantID, req.Email); err != nil {
		if errors.Is(err, humanauth.ErrEmailNotVerified) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "email_not_verified", "confirm your email to continue"))
			return
		}
		if errors.Is(err, humanauth.ErrNotOrgOwner) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "not_org_owner", "only an organization owner can send invitations"))
			return
		}
		if errors.Is(err, humanauth.ErrInvalidEmail) {
			httpx.WriteError(w, r, invalidEmail())
			return
		}
		if aerr := subscriptions.PlanLimitAPIError(err, false); aerr != nil {
			httpx.WriteError(w, r, aerr)
			return
		}
		slog.Default().Error("org_invite_failed", "error", err.Error())
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "could not send invitation"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"message": "invitation sent"})
}

type acceptInviteRequest struct {
	Token    string `json:"token"`
	Name     string `json:"name"`     // only used when the caller has no existing session
	Password string `json:"password"` // only used when the caller has no existing session
	// AcceptTerms is required when the caller has no session (a new account).
	AcceptTerms bool `json:"accept_terms"`
}

// HandleAcceptInvite is the single combined accept endpoint (operator
// decision): a caller with a valid human access token accepts under their
// existing account (email must match the invite); a caller with no
// Authorization header must supply name+password and is signed up and
// joined atomically in one call, keyed by the invite token. This route is
// intentionally NOT behind humanAuthMiddleware — that middleware would
// reject every unauthenticated (no-account-yet) request before this
// handler ever saw it — so the bearer token here is read directly and
// treated as optional.
func (h *HumanAuthHandler) HandleAcceptInvite(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req acceptInviteRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil || req.Token == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "token is required"))
		return
	}
	var existingHumanID string
	if token, ok := extractBearerHumanToken(r); ok {
		claims, err := h.Svc.VerifyAccessToken(r.Context(), token)
		if err != nil {
			writeTokenError(w, r, err)
			return
		}
		existingHumanID = claims.HumanID
	}
	if existingHumanID == "" && !req.AcceptTerms { // this would create a new account
		httpx.WriteError(w, r, termsNotAccepted())
		return
	}
	result, err := h.Svc.AcceptOrgInvitation(r.Context(), req.Token, existingHumanID, req.Name, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, humanauth.ErrInvalidCredentials):
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_credentials", "invalid email or password"))
		case errors.Is(err, database.ErrPlanLimit):
			httpx.WriteError(w, r, subscriptions.PlanLimitAPIError(err, false))
		case errors.Is(err, humanauth.ErrOrgInvitationInvalid):
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_invitation_token", "this invitation is invalid or has expired"))
		case errors.Is(err, humanauth.ErrOrgInvitationEmailMismatch):
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "invitation_email_mismatch", "this invitation was sent to a different email address"))
		case errors.Is(err, humanauth.ErrEmailTaken):
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "email_taken", "an account with this email already exists; log in and try again"))
		case passwordProblem(err) != nil:
			httpx.WriteError(w, r, passwordProblem(err))
		default:
			if existingHumanID == "" && strings.TrimSpace(req.Name) == "" {
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_invitation", "name is required"))
				return
			}
			if existingHumanID == "" && nameTooLong(req.Name) {
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_invitation", "name must be at most 200 characters"))
				return
			}
			slog.Default().Error("accept_invite_failed", "error", err.Error())
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "could not accept invitation"))
		}
		return
	}
	resp := map[string]any{"organization": orgResourceFrom(result.Tenant)}
	if result.Session != nil {
		resp["session"] = sessionResponseFrom(*result.Session)
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

type deleteAccountRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Code     string `json:"code"`
}

// HandleRequestAccountDeletion schedules the authenticated person's account
// (and any solo workspaces) for permanent deletion in 30 days, ends all
// sessions/keys/tokens immediately, and emails a 30-day undo link.
func (h *HumanAuthHandler) HandleRequestAccountDeletion(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing human session"))
		return
	}
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req deleteAccountRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "request body is not valid JSON"))
		return
	}
	res, err := h.Svc.RequestAccountDeletion(r.Context(), humanID, req.Email, req.Password, req.Code)
	if err != nil {
		switch {
		case errors.Is(err, humanauth.ErrDeleteEmailMismatch):
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "email_mismatch", "Type your email address to confirm."))
		case errors.Is(err, humanauth.ErrInvalidCredentials):
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_credentials", "Incorrect password."))
		case errors.Is(err, humanauth.ErrMFACodeInvalid):
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_mfa_code", "Enter a valid code from your authenticator app or a backup code."))
		case errors.Is(err, humanauth.ErrMFANotConfigured):
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "mfa_not_configured", "Authenticator codes cannot be checked right now. Use a backup code."))
		case errors.Is(err, humanauth.ErrMustTransferOwnership):
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "must_transfer_ownership", "Hand over ownership of your shared workspace before deleting your account."))
		case errors.Is(err, humanauth.ErrAccountAlreadyDeleting):
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "deletion_already_requested", "Account deletion is already scheduled."))
		case errors.Is(err, humanauth.ErrInvalidToken):
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		default:
			slog.Default().Error("account_deletion_failed", "human_id", humanID, "error", err.Error())
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "Could not delete your account. Try again."))
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{
		"deletion_requested_at": res.DeletionRequestedAt.UTC().Format(time.RFC3339),
		"purge_after":           res.PurgeAfter.UTC().Format(time.RFC3339),
	})
}

type cancelDeletionRequest struct {
	Token string `json:"token"`
}

// HandleCancelAccountDeletion consumes the single-use undo link emailed when
// account deletion was requested and restores the account if within 30 days.
func (h *HumanAuthHandler) HandleCancelAccountDeletion(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req cancelDeletionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&req); err != nil || strings.TrimSpace(req.Token) == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "token is required"))
		return
	}
	if err := h.Svc.CancelAccountDeletion(r.Context(), req.Token); err != nil {
		if errors.Is(err, humanauth.ErrAccountDeletionTokenInvalid) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_deletion_token", "This link is invalid or has expired."))
			return
		}
		slog.Default().Error("cancel_account_deletion_failed", "error", err.Error())
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "Could not restore your account. Try again."))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]bool{"restored": true})
}

// extractBearerHumanToken parses "Bearer <token>" the same way
// extractBearerToken does for API keys, kept separate so the two
// credential formats never share validation code paths.
func extractBearerHumanToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return "", false
	}
	return strings.TrimSpace(h[len(prefix):]), true
}

// HumanAuthMiddleware verifies a human JWT access token and attaches the
// human's ID to the request context. It is the human-session counterpart
// to authenticateMiddleware (API keys) and is never combined with it —
// each request is authenticated as EITHER a tenant (via API key) OR a
// human (via JWT), never both by the same middleware function.
func HumanAuthMiddleware(svc *humanauth.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := extractBearerHumanToken(r)
			if !ok {
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or malformed Authorization header"))
				return
			}
			claims, err := svc.VerifyAccessToken(r.Context(), token)
			if err != nil {
				writeTokenError(w, r, err)
				return
			}
			next.ServeHTTP(w, httpx.WithHumanSession(r, claims.HumanID, claims.SessionID))
		})
	}
}

// writeTokenError answers a failed access-token check: 401 only when the
// token is bad or its session ended. A failed session lookup (database
// down) is 503, so the web app keeps its refresh token instead of signing
// the person out.
func writeTokenError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, humanauth.ErrInvalidToken) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "access token is invalid or expired"))
		return
	}
	httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "authentication_unavailable", "authentication is temporarily unavailable"))
}

// nameTooLong matches the humans.name CHECK (length BETWEEN 1 AND 200), so a
// long name is a clear validation error instead of a server error.
func nameTooLong(name string) bool {
	return utf8.RuneCountInString(strings.TrimSpace(name)) > 200
}
