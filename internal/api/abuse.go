package api

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/subscriptions"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/idempotency"
	"github.com/Ferousco-dev/mailx/internal/observability"
	"github.com/Ferousco-dev/mailx/internal/ratelimit"
)

// Limiter is the slice of ratelimit.Store the API needs; tests substitute a
// failing one to prove the fail-closed behaviour.
type Limiter interface {
	Allow(ctx context.Context, buckets ...ratelimit.Bucket) (ratelimit.Decision, error)
	TenantRequestKey(tenantID string) string
	APIKeyGuardKey(tenantID, apiKeyRowID string) string
	TenantRecipientKey(tenantID string) string
}

// AbuseControls configures outbound abuse controls for the API. A nil
// *AbuseControls disables them (development and tests only; cmd/mailx refuses
// to run without them unless the operator opts out loudly).
//
// Failure policy (deliberate, documented in docs/design/design-v0.31.md): when the
// limiter store is unreachable, requests that send mail or change state FAIL
// CLOSED with 503 and Retry-After, because an unmetered outage would let a
// tenant send without limit. Read-only GETs FAIL OPEN, because they cannot send
// mail and refusing them would turn a Redis blip into a full API outage.
type AbuseControls struct {
	Limiter Limiter
	Policy  ratelimit.Policy
	Metrics *observability.Metrics
	Log     *slog.Logger
	// TrustedProxyCIDRs, when non-empty, lets authIPLimitMiddleware key on
	// the real client IP (from X-Forwarded-For) instead of the connection
	// peer when that peer is one of these trusted proxies — see
	// authIPLimitMiddleware's doc for why trusting X-Forwarded-For
	// unconditionally would be spoofable. Empty (the default) means no
	// proxy is trusted and RemoteAddr is always used, which is also
	// correct for a direct/self-hosted deployment with no reverse proxy.
	TrustedProxyCIDRs []*net.IPNet
}

// unavailableRetryAfter is what a client is told when the limiter or a capacity
// check cannot answer: short, because such outages are usually brief.
const (
	unavailableRetryAfter = 5
	capacityRetryAfter    = 30
)

func (a *AbuseControls) log() *slog.Logger {
	if a == nil || a.Log == nil {
		return observability.Discard()
	}
	return a.Log
}

// requestLimitMiddleware charges the tenant bucket and the API key's own guard
// bucket atomically (all or nothing) for every authenticated /v1 request. The
// tenant bucket is charged by every key, so creating more API keys never raises
// a tenant's limit; the key bucket only stops one key from using the whole tenant
// allowance. Refusals never charge either bucket.
func requestLimitMiddleware(a *AbuseControls) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if a == nil || a.Limiter == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tenantID := httpx.TenantFromContext(r.Context())
			keyID := httpx.APIKeyIDFromContext(r.Context())
			p := a.Policy
			dec, err := a.Limiter.Allow(r.Context(),
				ratelimit.Bucket{Key: a.Limiter.TenantRequestKey(tenantID), Rate: p.TenantRequestRate, Burst: p.TenantRequestBurst, Cost: 1},
				ratelimit.Bucket{Key: a.Limiter.APIKeyGuardKey(tenantID, keyID), Rate: p.KeyRequestRate, Burst: p.KeyRequestBurst, Cost: 1},
			)
			switch {
			case err != nil:
				a.Metrics.AbuseDecision("request", "unavailable")
				a.log().Error("rate_limiter_unavailable", "route_class", routeClass(r))
				if r.Method == http.MethodGet || r.Method == http.MethodHead {
					next.ServeHTTP(w, r) // fail open for reads
					return
				}
				e := httpx.NewError(httpx.ErrTemporarilyUnavailable, "rate_limiter_unavailable", "request limiting is temporarily unavailable; retry later")
				e.RetryAfter = unavailableRetryAfter
				httpx.WriteError(w, r, e)
			case dec.Impossible:
				a.Metrics.AbuseDecision("request", "impossible")
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "request limit is misconfigured"))
			case !dec.Allowed:
				a.Metrics.AbuseDecision("request", "limited")
				code, msg := "tenant_rate_limited", "this account has sent too many requests; retry after the interval in Retry-After"
				if dec.Denied == 1 {
					code, msg = "api_key_rate_limited", "this API key has sent too many requests; retry after the interval in Retry-After"
				}
				e := httpx.NewError(httpx.ErrRateLimited, code, msg)
				e.RetryAfter = ratelimit.RetryAfterSeconds(dec.RetryAfter)
				httpx.WriteError(w, r, e)
			default:
				a.Metrics.AbuseDecision("request", "allowed")
				next.ServeHTTP(w, r)
			}
		})
	}
}

// authIPLimitMiddleware protects the unauthenticated human-auth surface
// (POST /v1/auth/signup|login|refresh) from password-guessing/account-
// enumeration/signup-flooding — these requests are registered OUTSIDE the
// /v1/ authenticated chain (see routes.go's comment on why) and so never
// pass through requestLimitMiddleware, which is keyed by tenant/API key
// that don't exist yet at this point. The only identity available
// pre-auth is the client's IP.
//
// Uses RemoteAddr by default (see authClientIP) - a self-hosted deployment
// with no reverse proxy in front of MailX gets a real, unspoofable client
// IP this way. A deployment that DOES sit behind a reverse proxy must set
// AbuseControls.TrustedProxyCIDRs (MAILX_TRUSTED_PROXY_CIDRS) for this to
// key on the real client instead of the proxy's own IP for every caller —
// without that, every client behind the proxy shares one bucket and can
// starve each other's login/refresh attempts. Trusting X-Forwarded-For
// unconditionally instead (with no allowlist) would let any caller spoof a
// different IP per request and bypass this entirely, so it is only
// consulted when the immediate peer is a configured trusted proxy.
func authIPLimitMiddleware(a *AbuseControls) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if a == nil || a.Limiter == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := authClientIP(r, a.TrustedProxyCIDRs)
			p := a.Policy
			dec, err := a.Limiter.Allow(r.Context(),
				ratelimit.Bucket{Key: "auth:ip:" + ip, Rate: p.AuthIPRate, Burst: p.AuthIPBurst, Cost: 1},
			)
			switch {
			case err != nil:
				a.Metrics.AbuseDecision("auth", "unavailable")
				a.log().Error("rate_limiter_unavailable", "route_class", "auth")
				e := httpx.NewError(httpx.ErrTemporarilyUnavailable, "rate_limiter_unavailable", "request limiting is temporarily unavailable; retry later")
				e.RetryAfter = unavailableRetryAfter
				httpx.WriteError(w, r, e)
			case dec.Impossible:
				a.Metrics.AbuseDecision("auth", "impossible")
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "request limit is misconfigured"))
			case !dec.Allowed:
				a.Metrics.AbuseDecision("auth", "limited")
				e := httpx.NewError(httpx.ErrRateLimited, "auth_rate_limited", "too many authentication attempts from this address; retry after the interval in Retry-After")
				e.RetryAfter = ratelimit.RetryAfterSeconds(dec.RetryAfter)
				httpx.WriteError(w, r, e)
			default:
				a.Metrics.AbuseDecision("auth", "allowed")
				next.ServeHTTP(w, r)
			}
		})
	}
}

// passwordResetIPLimitMiddleware protects POST /v1/auth/forgot-password
// and /v1/auth/reset-password with their OWN, much tighter bucket than
// authIPLimitMiddleware — see Policy.PasswordResetIPRate's doc for why a
// shared bucket with login would be too permissive here (forgot-password
// sends real email on every call; a shared budget sized for login-guessing
// resistance would let a caller email-bomb a victim far more cheaply than
// intended).
func passwordResetIPLimitMiddleware(a *AbuseControls) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if a == nil || a.Limiter == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := authClientIP(r, a.TrustedProxyCIDRs)
			p := a.Policy
			dec, err := a.Limiter.Allow(r.Context(),
				ratelimit.Bucket{Key: "auth:reset:ip:" + ip, Rate: p.PasswordResetIPRate, Burst: p.PasswordResetIPBurst, Cost: 1},
			)
			switch {
			case err != nil:
				a.Metrics.AbuseDecision("password_reset", "unavailable")
				a.log().Error("rate_limiter_unavailable", "route_class", "password_reset")
				e := httpx.NewError(httpx.ErrTemporarilyUnavailable, "rate_limiter_unavailable", "request limiting is temporarily unavailable; retry later")
				e.RetryAfter = unavailableRetryAfter
				httpx.WriteError(w, r, e)
			case dec.Impossible:
				a.Metrics.AbuseDecision("password_reset", "impossible")
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "request limit is misconfigured"))
			case !dec.Allowed:
				a.Metrics.AbuseDecision("password_reset", "limited")
				e := httpx.NewError(httpx.ErrRateLimited, "password_reset_rate_limited", "too many password reset attempts from this address; retry after the interval in Retry-After")
				e.RetryAfter = ratelimit.RetryAfterSeconds(dec.RetryAfter)
				httpx.WriteError(w, r, e)
			default:
				a.Metrics.AbuseDecision("password_reset", "allowed")
				next.ServeHTTP(w, r)
			}
		})
	}
}

// emailVerificationResendIPLimitMiddleware protects POST
// /v1/auth/resend-verification with its own bucket, same tightness class
// as passwordResetIPLimitMiddleware: every call can send a real email.
func emailVerificationResendIPLimitMiddleware(a *AbuseControls) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if a == nil || a.Limiter == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := authClientIP(r, a.TrustedProxyCIDRs)
			p := a.Policy
			dec, err := a.Limiter.Allow(r.Context(),
				ratelimit.Bucket{Key: "auth:verify-resend:ip:" + ip, Rate: p.EmailVerificationResendIPRate, Burst: p.EmailVerificationResendIPBurst, Cost: 1},
			)
			switch {
			case err != nil:
				a.Metrics.AbuseDecision("email_verification_resend", "unavailable")
				a.log().Error("rate_limiter_unavailable", "route_class", "email_verification_resend")
				e := httpx.NewError(httpx.ErrTemporarilyUnavailable, "rate_limiter_unavailable", "request limiting is temporarily unavailable; retry later")
				e.RetryAfter = unavailableRetryAfter
				httpx.WriteError(w, r, e)
			case dec.Impossible:
				a.Metrics.AbuseDecision("email_verification_resend", "impossible")
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "request limit is misconfigured"))
			case !dec.Allowed:
				a.Metrics.AbuseDecision("email_verification_resend", "limited")
				e := httpx.NewError(httpx.ErrRateLimited, "email_verification_resend_rate_limited", "too many verification email requests from this address; retry after the interval in Retry-After")
				e.RetryAfter = ratelimit.RetryAfterSeconds(dec.RetryAfter)
				httpx.WriteError(w, r, e)
			default:
				a.Metrics.AbuseDecision("email_verification_resend", "allowed")
				next.ServeHTTP(w, r)
			}
		})
	}
}

// orgInviteLimitMiddleware protects POST /v1/orgs/{id}/invites with its own
// tighter bucket, keyed by the inviting human's ID rather than IP — unlike
// the auth-surface middlewares above, this route is already authenticated
// (behind humanAuthMiddleware, which must run first) so a stable, unspoofable
// identity is available. See Policy.OrgInviteRate's doc for why a shared
// bucket with ordinary API traffic would be too permissive here (this
// triggers a real outbound email per call).
func orgInviteLimitMiddleware(a *AbuseControls) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if a == nil || a.Limiter == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			humanID, _ := httpx.HumanIDFromContext(r.Context())
			p := a.Policy
			dec, err := a.Limiter.Allow(r.Context(),
				ratelimit.Bucket{Key: "org:invite:human:" + humanID, Rate: p.OrgInviteRate, Burst: p.OrgInviteBurst, Cost: 1},
			)
			switch {
			case err != nil:
				a.Metrics.AbuseDecision("org_invite", "unavailable")
				a.log().Error("rate_limiter_unavailable", "route_class", "org_invite")
				e := httpx.NewError(httpx.ErrTemporarilyUnavailable, "rate_limiter_unavailable", "request limiting is temporarily unavailable; retry later")
				e.RetryAfter = unavailableRetryAfter
				httpx.WriteError(w, r, e)
			case dec.Impossible:
				a.Metrics.AbuseDecision("org_invite", "impossible")
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "request limit is misconfigured"))
			case !dec.Allowed:
				a.Metrics.AbuseDecision("org_invite", "limited")
				e := httpx.NewError(httpx.ErrRateLimited, "org_invite_rate_limited", "too many invitations sent; retry after the interval in Retry-After")
				e.RetryAfter = ratelimit.RetryAfterSeconds(dec.RetryAfter)
				httpx.WriteError(w, r, e)
			default:
				a.Metrics.AbuseDecision("org_invite", "allowed")
				next.ServeHTTP(w, r)
			}
		})
	}
}

// orgInviteAcceptIPLimitMiddleware protects the public POST
// /v1/orgs/invites/accept route, which is unauthenticated (the invitee has
// no session or API key yet - the invite token itself is the credential)
// and, on the no-account-yet path, runs a full bcrypt hash before the
// single-use token is atomically consumed. Without a limit, concurrent
// requests against one valid invitation could exhaust server CPU on
// repeated expensive hashing before any of them wins the race (Greptile
// P1, PR #23). Reuses AuthIPRate/AuthIPBurst rather than a new bucket:
// this route is the same cost class as Login (one bcrypt op per call) and
// carries no extra email-sending risk that would justify a tighter budget
// like PasswordResetIPRate's.
func orgInviteAcceptIPLimitMiddleware(a *AbuseControls) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if a == nil || a.Limiter == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := authClientIP(r, a.TrustedProxyCIDRs)
			p := a.Policy
			dec, err := a.Limiter.Allow(r.Context(),
				ratelimit.Bucket{Key: "org:invite:accept:ip:" + ip, Rate: p.AuthIPRate, Burst: p.AuthIPBurst, Cost: 1},
			)
			switch {
			case err != nil:
				a.Metrics.AbuseDecision("org_invite_accept", "unavailable")
				a.log().Error("rate_limiter_unavailable", "route_class", "org_invite_accept")
				e := httpx.NewError(httpx.ErrTemporarilyUnavailable, "rate_limiter_unavailable", "request limiting is temporarily unavailable; retry later")
				e.RetryAfter = unavailableRetryAfter
				httpx.WriteError(w, r, e)
			case dec.Impossible:
				a.Metrics.AbuseDecision("org_invite_accept", "impossible")
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "request limit is misconfigured"))
			case !dec.Allowed:
				a.Metrics.AbuseDecision("org_invite_accept", "limited")
				e := httpx.NewError(httpx.ErrRateLimited, "org_invite_accept_rate_limited", "too many invitation-acceptance attempts from this address; retry after the interval in Retry-After")
				e.RetryAfter = ratelimit.RetryAfterSeconds(dec.RetryAfter)
				httpx.WriteError(w, r, e)
			default:
				a.Metrics.AbuseDecision("org_invite_accept", "allowed")
				next.ServeHTTP(w, r)
			}
		})
	}
}

// authClientIP returns the IP to key the auth rate limiter on: the
// connection peer (RemoteAddr), UNLESS that peer is a configured trusted
// proxy, in which case the rightmost entry of X-Forwarded-For is used
// instead - the entry the trusted proxy itself appended, describing
// whoever it received the request from. Only the rightmost entry is ever
// trusted, even with a multi-hop header: this deployment only vouches for
// its own immediately-adjacent proxy, not for arbitrary earlier hops a
// client could have forged into the header before it ever reached that
// proxy.
func authClientIP(r *http.Request, trusted []*net.IPNet) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr // no port present (e.g. unix socket, some test harnesses)
	}
	if len(trusted) == 0 {
		return peer
	}
	peerIP := net.ParseIP(peer)
	if peerIP == nil {
		return peer
	}
	isTrusted := false
	for _, cidr := range trusted {
		if cidr.Contains(peerIP) {
			isTrusted = true
			break
		}
	}
	if !isTrusted {
		return peer
	}
	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" {
		return peer
	}
	parts := strings.Split(xff, ",")
	client := strings.TrimSpace(parts[len(parts)-1])
	if client == "" {
		return peer
	}
	return client
}

func routeClass(r *http.Request) string {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return "read"
	}
	return "write"
}

// admitSend applies the send-only controls after the request has passed every
// validation and (when an Idempotency-Key was supplied) owns its idempotency
// claim. Order is cheapest and least side-effecting first: the durable per-tenant
// queue cap, the global dispatch backpressure, and only then the recipient bucket,
// so a refusal by an earlier check never spends recipient tokens. It returns nil to
// proceed. On any refusal the caller must release the idempotency claim.
func (h *emailHandler) admitSend(ctx context.Context, tenantID string, deliverable int) *httpx.APIError {
	// Plan daily volume (DEC-222) first: it is independent of abuse
	// controls and inert unless plan enforcement is enabled (DEC-221).
	if err := h.db.CheckDailySendLimit(ctx, tenantID, 1); err != nil {
		if aerr := subscriptions.PlanLimitAPIError(err, true); aerr != nil {
			return aerr
		}
		return httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check the plan's daily limit")
	}
	a := h.abuse
	if a == nil {
		return nil
	}
	p := a.Policy

	queued, err := h.db.CountTenantQueued(ctx, tenantID, p.TenantMaxQueuedMessages)
	if err != nil {
		return httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check the account's queue")
	}
	if queued >= p.TenantMaxQueuedMessages {
		a.Metrics.AbuseDecision("tenant_queue", "limited")
		e := httpx.NewError(httpx.ErrRateLimited, "tenant_queue_full", "this account has too many undelivered messages; retry after they drain")
		e.RetryAfter = capacityRetryAfter
		return e
	}
	a.Metrics.AbuseDecision("tenant_queue", "allowed")

	pending, err := h.db.CountPendingOutbox(ctx, p.MaxPendingDispatch)
	if err != nil {
		return httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check system capacity")
	}
	if pending >= p.MaxPendingDispatch {
		a.Metrics.AbuseDecision("backpressure", "limited")
		e := httpx.NewError(httpx.ErrTemporarilyUnavailable, "system_busy", "MailX is temporarily at capacity; retry later")
		e.RetryAfter = capacityRetryAfter
		return e
	}
	a.Metrics.AbuseDecision("backpressure", "allowed")

	dec, err := a.Limiter.Allow(ctx, ratelimit.Bucket{
		Key: a.Limiter.TenantRecipientKey(tenantID), Rate: p.TenantRecipientRate, Burst: p.TenantRecipientBurst, Cost: deliverable,
	})
	switch {
	case err != nil:
		a.Metrics.AbuseDecision("recipient", "unavailable")
		a.log().Error("rate_limiter_unavailable", "route_class", "send")
		e := httpx.NewError(httpx.ErrTemporarilyUnavailable, "rate_limiter_unavailable", "sending limits are temporarily unavailable; retry later")
		e.RetryAfter = unavailableRetryAfter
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
func (h *emailHandler) releaseClaim(tenantID string, c *database.IdempotencyCompletion, claimedAt time.Time) {
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), 2*time.Second)
	defer cancel()
	if err := h.db.ReleaseIdempotencyClaim(ctx, tenantID, idempotency.OperationEmailsCreate, c.IdempotencyKey, c.Fingerprint, claimedAt); err != nil {
		h.abuse.log().Warn("idempotency_claim_release_failed")
	}
}

// mfaVerifyIPLimitMiddleware protects /v1/auth/mfa/verify and
// /v1/auth/mfa/confirm with their own tight per-IP bucket
// (Policy.MFAVerifyIPRate): a 6-digit code is brute-forceable, so neither the
// login bucket nor the general tenant buckets are tight enough.
func mfaVerifyIPLimitMiddleware(a *AbuseControls) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if a == nil || a.Limiter == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := authClientIP(r, a.TrustedProxyCIDRs)
			p := a.Policy
			dec, err := a.Limiter.Allow(r.Context(),
				ratelimit.Bucket{Key: "auth:mfa:ip:" + ip, Rate: p.MFAVerifyIPRate, Burst: p.MFAVerifyIPBurst, Cost: 1},
			)
			switch {
			case err != nil:
				a.Metrics.AbuseDecision("mfa_verify", "unavailable")
				a.log().Error("rate_limiter_unavailable", "route_class", "mfa_verify")
				e := httpx.NewError(httpx.ErrTemporarilyUnavailable, "rate_limiter_unavailable", "request limiting is temporarily unavailable; retry later")
				e.RetryAfter = unavailableRetryAfter
				httpx.WriteError(w, r, e)
			case dec.Impossible:
				a.Metrics.AbuseDecision("mfa_verify", "impossible")
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "request limit is misconfigured"))
			case !dec.Allowed:
				a.Metrics.AbuseDecision("mfa_verify", "limited")
				e := httpx.NewError(httpx.ErrRateLimited, "mfa_rate_limited", "too many MFA attempts from this address; retry after the interval in Retry-After")
				e.RetryAfter = ratelimit.RetryAfterSeconds(dec.RetryAfter)
				httpx.WriteError(w, r, e)
			default:
				a.Metrics.AbuseDecision("mfa_verify", "allowed")
				next.ServeHTTP(w, r)
			}
		})
	}
}
