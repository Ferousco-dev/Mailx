package accounts

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/database"
)

// DashboardHandler serves the human-JWT dashboard surface (v0.47 phase 3a):
// /v1/me and the per-org detail/member/invite/analytics routes. Every route
// sits behind humanAuthMiddleware. Authorization posture (DEC-228): a
// non-member always gets 404 organization_not_found (no enumeration); a
// member who is not an owner gets 403 not_org_owner on owner-only routes.
type DashboardHandler struct {
	DB  *database.DB
	Now func() time.Time
	// RequireVerifiedEmail gates owner actions on a confirmed email. Set
	// only when the server can send the confirmation link (DEC-265).
	RequireVerifiedEmail bool
}

const (
	maxDisplayNameLen = 200
	maxURLLen         = 2048
)

// orgAccess resolves the caller and the {id} org, enforcing membership (and
// ownership when ownerOnly). It writes the error response and returns ok=false
// on any failure.
func (h *DashboardHandler) orgAccess(w http.ResponseWriter, r *http.Request, ownerOnly bool) (humanID, tenantID string, ok bool) {
	humanID, ok = httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return "", "", false
	}
	tenantID = r.PathValue("id")
	role, verified, err := h.DB.DashboardAccess(r.Context(), tenantID, humanID)
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "organization_not_found", "organization not found"))
		return "", "", false
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check organization access"))
		return "", "", false
	}
	if ownerOnly && role != "owner" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "not_org_owner", "only an organization owner can do this"))
		return "", "", false
	}
	if !verified && h.RequireVerifiedEmail { // every organization action needs a confirmed email (DEC-265)
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "email_not_verified", "confirm your email to continue"))
		return "", "", false
	}
	return humanID, tenantID, true
}

// patchBody is the shared {name?, <url field>?} PATCH shape. A present
// empty URL clears it; an absent field is left unchanged.
type patchBody struct {
	Name      *string `json:"name"`
	AvatarURL *string `json:"avatar_url"`
	LogoURL   *string `json:"logo_url"`
}

func decodePatch(w http.ResponseWriter, r *http.Request) (patchBody, *httpx.APIError) {
	var p patchBody
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		return p, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.MaxBodyBytes)).Decode(&p); err != nil {
		return p, httpx.NewError(httpx.ErrInvalidRequest, "invalid_json", "request body is not valid JSON")
	}
	if p.Name != nil {
		n := strings.TrimSpace(*p.Name)
		if n == "" || len(n) > maxDisplayNameLen {
			return p, httpx.NewError(httpx.ErrValidation, "invalid_name", "name must be 1-200 characters")
		}
		p.Name = &n
	}
	for _, u := range []*string{p.AvatarURL, p.LogoURL} {
		if u != nil && *u != "" && !validHTTPURL(*u) {
			return p, httpx.NewError(httpx.ErrValidation, "invalid_url", "URL must be an absolute http(s) URL of at most 2048 characters")
		}
	}
	return p, nil
}

func validHTTPURL(s string) bool {
	if len(s) > maxURLLen {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func rfc3339Ptr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

type meResponse struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Email       string  `json:"email"`
	AvatarURL   *string `json:"avatar_url"`
	LastLoginAt *string `json:"last_login_at"`
	// EmailVerifiedAt is null until verified. When
	// EmailVerificationRequired, the account cannot act on an
	// organization until it is set (DEC-265).
	EmailVerifiedAt           *string `json:"email_verified_at"`
	EmailVerificationRequired bool    `json:"email_verification_required"`
	CreatedAt                 string  `json:"created_at"`
	// MFAEnabled says whether two-step sign-in is on, so the settings
	// page can offer to turn it on or off.
	MFAEnabled bool `json:"mfa_enabled"`
	// HasPassword reports whether the account has a usable password
	// (false for OAuth-only accounts that have not set a password yet).
	HasPassword   bool          `json:"has_password"`
	Organizations []orgResource `json:"organizations"`
}

func (h *DashboardHandler) writeMe(w http.ResponseWriter, r *http.Request, humanID string) {
	hu, err := h.DB.GetHuman(r.Context(), humanID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
			return
		}
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load profile"))
		return
	}
	tenants, err := h.DB.ListOrganizationsForHuman(r.Context(), humanID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list organizations"))
		return
	}
	orgs := make([]orgResource, 0, len(tenants))
	for _, t := range tenants {
		orgs = append(orgs, orgResourceFrom(t))
	}
	httpx.WriteJSON(w, http.StatusOK, meResponse{
		ID: hu.ID, Name: hu.Name, Email: hu.Email, AvatarURL: hu.AvatarURL,
		LastLoginAt: rfc3339Ptr(hu.LastLoginAt), EmailVerifiedAt: rfc3339Ptr(hu.EmailVerifiedAt), EmailVerificationRequired: h.RequireVerifiedEmail, CreatedAt: hu.CreatedAt.UTC().Format(time.RFC3339),
		MFAEnabled: hu.MFAEnabled, HasPassword: hu.HasPassword(), Organizations: orgs,
	})
}

func (h *DashboardHandler) HandleGetMe(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	h.writeMe(w, r, humanID)
}

func (h *DashboardHandler) HandlePatchMe(w http.ResponseWriter, r *http.Request) {
	humanID, ok := httpx.HumanIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_access_token", "missing or invalid access token"))
		return
	}
	p, aerr := decodePatch(w, r)
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	if p.LogoURL != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_field", "only name and avatar_url can be updated"))
		return
	}
	if err := h.DB.UpdateHumanProfile(r.Context(), humanID, p.Name, p.AvatarURL); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to update profile"))
		return
	}
	h.writeMe(w, r, humanID)
}

type orgDetailResponse struct {
	ID                   string  `json:"id"`
	Name                 string  `json:"name"`
	LogoURL              *string `json:"logo_url"`
	Plan                 string  `json:"plan"`
	PlanStatus           string  `json:"plan_status"`
	PlanCurrentPeriodEnd *string `json:"plan_current_period_end"`
	CreatedAt            string  `json:"created_at"`
}

func (h *DashboardHandler) writeOrg(w http.ResponseWriter, r *http.Request, tenantID string) {
	t, err := h.DB.GetTenant(r.Context(), tenantID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load organization"))
		return
	}
	tp, err := h.DB.GetTenantPlan(r.Context(), tenantID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load plan"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, orgDetailResponse{
		ID: t.ID, Name: t.Name, LogoURL: t.LogoURL, Plan: tp.Plan, PlanStatus: tp.Status,
		PlanCurrentPeriodEnd: rfc3339Ptr(tp.CurrentPeriodEnd), CreatedAt: t.CreatedAt.UTC().Format(time.RFC3339),
	})
}

func (h *DashboardHandler) HandleGetOrg(w http.ResponseWriter, r *http.Request) {
	if _, tenantID, ok := h.orgAccess(w, r, false); ok {
		h.writeOrg(w, r, tenantID)
	}
}

func (h *DashboardHandler) HandlePatchOrg(w http.ResponseWriter, r *http.Request) {
	_, tenantID, ok := h.orgAccess(w, r, true)
	if !ok {
		return
	}
	p, aerr := decodePatch(w, r)
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	if p.AvatarURL != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_field", "only name and logo_url can be updated"))
		return
	}
	if err := h.DB.UpdateOrganization(r.Context(), tenantID, p.Name, p.LogoURL); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to update organization"))
		return
	}
	h.writeOrg(w, r, tenantID)
}

type memberResource struct {
	HumanID   string  `json:"human_id"`
	Name      string  `json:"name"`
	Email     string  `json:"email"`
	AvatarURL *string `json:"avatar_url"`
	Role      string  `json:"role"`
	JoinedAt  string  `json:"joined_at"`
}

func (h *DashboardHandler) HandleListMembers(w http.ResponseWriter, r *http.Request) {
	_, tenantID, ok := h.orgAccess(w, r, false)
	if !ok {
		return
	}
	ms, err := h.DB.ListTenantMembers(r.Context(), tenantID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list members"))
		return
	}
	out := make([]memberResource, 0, len(ms))
	for _, m := range ms {
		out = append(out, memberResource{HumanID: m.HumanID, Name: m.Name, Email: m.Email, AvatarURL: m.AvatarURL, Role: m.Role, JoinedAt: m.JoinedAt.UTC().Format(time.RFC3339)})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (h *DashboardHandler) HandleRemoveMember(w http.ResponseWriter, r *http.Request) {
	humanID, tenantID, ok := h.orgAccess(w, r, true)
	if !ok {
		return
	}
	err := h.DB.RemoveTenantMember(r.Context(), tenantID, humanID, r.PathValue("humanId"))
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, database.ErrCannotRemoveSelf):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "cannot_remove_self", "owners cannot remove themselves; leaving or transferring ownership is not supported yet"))
	case errors.Is(err, database.ErrLastOwner):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "last_owner", "an organization must keep at least one owner"))
	case errors.Is(err, database.ErrNotTenantOwner):
		// Lost ownership between the pre-check and the locked re-check.
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "not_org_owner", "only an organization owner can do this"))
	case errors.Is(err, database.ErrNotFound):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "member_not_found", "member not found"))
	default:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to remove member"))
	}
}

type inviteResource struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	InvitedBy string `json:"invited_by"`
	ExpiresAt string `json:"expires_at"`
	CreatedAt string `json:"created_at"`
}

func (h *DashboardHandler) HandleListInvites(w http.ResponseWriter, r *http.Request) {
	_, tenantID, ok := h.orgAccess(w, r, true)
	if !ok {
		return
	}
	invs, err := h.DB.ListPendingOrgInvitations(r.Context(), tenantID, h.Now())
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list invitations"))
		return
	}
	out := make([]inviteResource, 0, len(invs))
	for _, i := range invs {
		out = append(out, inviteResource{ID: i.ID, Email: i.RawEmail, InvitedBy: i.InvitedBy, ExpiresAt: i.ExpiresAt.UTC().Format(time.RFC3339), CreatedAt: i.CreatedAt.UTC().Format(time.RFC3339)})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (h *DashboardHandler) HandleRevokeInvite(w http.ResponseWriter, r *http.Request) {
	_, tenantID, ok := h.orgAccess(w, r, true)
	if !ok {
		return
	}
	err := h.DB.RevokeOrgInvitation(r.Context(), tenantID, r.PathValue("inviteId"), h.Now())
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, database.ErrNotFound):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "invitation_not_found", "invitation not found"))
	default:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to revoke invitation"))
	}
}

// OrgAnalytics adapts an API-key analytics handler to the human-JWT org
// route: after the membership check it attaches the org as the request's
// tenant (withTenant, the single tenant-identity entry point) and delegates,
// so the analytics query/response code is shared, not duplicated (DEC-230).
func (h *DashboardHandler) OrgAnalytics(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, tenantID, ok := h.orgAccess(w, r, false); ok {
			next(w, r.WithContext(httpx.WithTenant(r.Context(), tenantID)))
		}
	}
}
