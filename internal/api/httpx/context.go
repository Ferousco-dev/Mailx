package httpx

import (
	"context"
	"net/http"
)

// ctxKey is a private type so context values here can never collide with
// keys set by other packages (including future v0.19 auth middleware).
type ctxKey int

const (
	tenantKey ctxKey = iota
	requestIDKey
	scopesKey
	apiKeyIDKey
	humanIDKey
	humanSessionIDKey
)

// WithTenant is the ONLY place a request's tenant identity is attached to
// its context. v0.19 replaces just the middleware that calls this (deriving
// the tenant from an API key instead of the v0.18 development mechanism —
// see middleware.go's devTenant) — handlers never change.
func WithTenant(ctx context.Context, tenantID string) context.Context {
	return context.WithValue(ctx, tenantKey, tenantID)
}

// TenantFromContext panics if called on a request that did not go through
// the tenant middleware — every route under /v1 must, so this is a
// programmer error, not a runtime condition to handle gracefully.
func TenantFromContext(ctx context.Context) string {
	id, ok := ctx.Value(tenantKey).(string)
	if !ok || id == "" {
		panic("api: request has no tenant in context; the tenant middleware was not applied to this route")
	}
	return id
}

func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

func RequestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

// WithAuth attaches the authenticated request's scopes and the api_keys
// row id (for logging only — never the key's public key_id or secret) to
// tenant+request context in one call, set by authenticateMiddleware.
func WithAuth(ctx context.Context, scopes []string, apiKeyRowID string) context.Context {
	ctx = context.WithValue(ctx, scopesKey, scopes)
	return context.WithValue(ctx, apiKeyIDKey, apiKeyRowID)
}

func scopesFromContext(ctx context.Context) []string {
	scopes, _ := ctx.Value(scopesKey).([]string)
	return scopes
}

// WithHumanID attaches a human-session (JWT) identity to the context —
// set only by humanAuthMiddleware, never by authenticateMiddleware (API
// keys). The two identity kinds are read by disjoint sets of handlers.
func WithHumanID(r *http.Request, humanID string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), humanIDKey, humanID))
}

// WithHumanSession attaches both human ID and the JWT's refresh-session ID
// (`sid`) to the request context.
func WithHumanSession(r *http.Request, humanID, sessionID string) *http.Request {
	ctx := context.WithValue(r.Context(), humanIDKey, humanID)
	ctx = context.WithValue(ctx, humanSessionIDKey, sessionID)
	return r.WithContext(ctx)
}

func HumanIDFromContext(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(humanIDKey).(string)
	if !ok || id == "" {
		return "", false
	}
	return id, true
}

func HumanSessionIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(humanSessionIDKey).(string)
	return id
}

func HasScope(ctx context.Context, scope string) bool {
	for _, s := range scopesFromContext(ctx) {
		if s == scope {
			return true
		}
	}
	return false
}

// APIKeyIDFromContext returns the authenticated API key's row id, or "".
func APIKeyIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(apiKeyIDKey).(string)
	return id
}
