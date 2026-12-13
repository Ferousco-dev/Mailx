package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/humanauth"
)

// authService is the narrow seam authenticateMiddleware depends on —
// *auth.Service satisfies it in production; tests can substitute a fake
// without a real PostgreSQL connection.
type authService interface {
	Authenticate(ctx context.Context, raw string) (database.APIKey, error)
}

// dashboardAuth lets the web app call the tenant API with a browser session
// instead of an API key (DEC-265). *humanauth.Service satisfies it.
type dashboardAuth interface {
	AuthenticateDashboard(ctx context.Context, token, tenantID string) (humanID, role string, err error)
}

// OrgHeader names the organization a dashboard request acts for. Its
// presence is what selects session auth; API keys never send it.
const OrgHeader = "X-MailX-Org"

// dashboardScopes maps a member's role to API scopes: owners can do what
// any key can; members can read everything and send.
func dashboardScopes(role string) []string {
	var out []string
	for _, s := range auth.ValidScopes {
		if role == "owner" || s == auth.ScopeEmailsSend || strings.HasSuffix(string(s), ":read") {
			out = append(out, string(s))
		}
	}
	return out
}

// maxCredentialLen bounds the Authorization header value before any
// parsing work — an attacker sending megabytes of garbage should fail
// fast, not walk the full string first.
const maxCredentialLen = 512

// authenticateMiddleware is v0.19's replacement for v0.18's
// devTenantMiddleware: it is now the ONLY place a request's tenant
// identity is determined (still via context.go's withTenant — this
// function is the sole caller from here on) and additionally attaches
// the authenticated key's scopes for requireScope to check. Every
// failure mode below produces the SAME external 401 response
// (authentication_error/invalid_api_key) — see the package doc on why
// external callers must never be able to distinguish "no such key" from
// "wrong secret" from "revoked" from "expired": that distinction is
// exactly what would let an attacker enumerate valid key identifiers.
func authenticateMiddleware(svc authService, dash ...dashboardAuth) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, err := extractBearerToken(r)
			if err != nil {
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_api_key", "missing or malformed Authorization header"))
				return
			}
			if org := r.Header.Get(OrgHeader); org != "" {
				var d dashboardAuth
				if len(dash) > 0 {
					d = dash[0]
				}
				serveDashboard(w, r, next, d, raw, org)
				return
			}
			record, err := svc.Authenticate(r.Context(), raw)
			if err != nil {
				if errors.Is(err, auth.ErrUnavailable) {
					// Fail closed: an unreachable source of truth must
					// never be treated as "request is authenticated".
					httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "authentication_unavailable", "authentication is temporarily unavailable"))
					return
				}
				// ErrUnknownKey, ErrWrongSecret, ErrRevoked, ErrExpired all
				// collapse to the same generic response — see doc above.
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_api_key", "invalid API key"))
				return
			}
			if m := httpx.MetaFromContext(r.Context()); m != nil {
				m.TenantID = record.TenantID
			}
			ctx := httpx.WithTenant(r.Context(), record.TenantID)
			ctx = httpx.WithAuth(ctx, record.Scopes, record.ID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// serveDashboard authenticates a browser session acting for org. Every
// refusal is generic except an unverified email, which the web app must be
// able to tell apart to send the person to the verify page.
func serveDashboard(w http.ResponseWriter, r *http.Request, next http.Handler, d dashboardAuth, token, org string) {
	if d == nil || len(org) > 64 {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_session", "sign in again"))
		return
	}
	humanID, role, err := d.AuthenticateDashboard(r.Context(), token, org)
	switch {
	case errors.Is(err, humanauth.ErrEmailNotVerified):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "email_not_verified", "confirm your email to continue"))
		return
	case errors.Is(err, humanauth.ErrNotMember):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "organization_not_found", "organization not found"))
		return
	case errors.Is(err, humanauth.ErrInvalidToken):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrAuthentication, "invalid_session", "sign in again"))
		return
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "authentication_unavailable", "authentication is temporarily unavailable"))
		return
	}
	if m := httpx.MetaFromContext(r.Context()); m != nil {
		m.TenantID = org
	}
	ctx := httpx.WithTenant(r.Context(), org)
	ctx = httpx.WithAuth(ctx, dashboardScopes(role), "session:"+humanID)
	next.ServeHTTP(w, r.WithContext(ctx))
}

// extractBearerToken applies the strict parsing the spec calls out:
// exactly one Authorization header, exactly the "Bearer " scheme, a
// non-empty token bounded to a sane length before any further work.
func extractBearerToken(r *http.Request) (string, error) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return "", errMissingAuth
	}
	const prefix = "Bearer "
	v := values[0]
	if len(v) <= len(prefix) || !strings.HasPrefix(v, prefix) {
		return "", errMissingAuth
	}
	token := strings.TrimSpace(v[len(prefix):])
	if token == "" || len(token) > maxCredentialLen {
		return "", errMissingAuth
	}
	return token, nil
}

var errMissingAuth = errors.New("api: missing or malformed authorization")

// requireScope wraps a single route (not the whole /v1 subtree — routes
// need different scopes) and enforces authorization AFTER authentication
// has already run. A valid, authenticated key lacking the scope gets 403,
// distinct from every 401 case above — see the package doc's 401-vs-403
// split.
func requireScope(scope auth.Scope) func(http.HandlerFunc) http.HandlerFunc {
	return requireAnyScope(scope)
}

// requireAnyScope passes when the key holds at least one of scopes.
func requireAnyScope(scopes ...auth.Scope) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			allowed := false
			for _, s := range scopes {
				allowed = allowed || httpx.HasScope(r.Context(), string(s))
			}
			if !allowed {
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "insufficient_scope", "this API key does not have the required scope"))
				return
			}
			next.ServeHTTP(w, r)
		}
	}
}
