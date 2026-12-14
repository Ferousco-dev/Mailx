package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/accounts"

	"github.com/Ferousco-dev/mailx/internal/api/campaigns"

	"github.com/Ferousco-dev/mailx/internal/api/emails"

	"github.com/Ferousco-dev/mailx/internal/api/contactbook"

	"github.com/Ferousco-dev/mailx/internal/api/senders"

	"github.com/Ferousco-dev/mailx/internal/api/blocklist"

	"github.com/Ferousco-dev/mailx/internal/api/docs"

	"github.com/Ferousco-dev/mailx/internal/api/feedbackapi"

	"github.com/Ferousco-dev/mailx/internal/api/tracker"

	"github.com/Ferousco-dev/mailx/internal/api/eventhooks"

	"github.com/Ferousco-dev/mailx/internal/api/mailtemplates"

	"github.com/Ferousco-dev/mailx/internal/api/insights"

	"github.com/Ferousco-dev/mailx/internal/api/limits"

	"github.com/Ferousco-dev/mailx/internal/api/subscriptions"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/bimi"
	"github.com/Ferousco-dev/mailx/internal/dkim"
	"github.com/Ferousco-dev/mailx/internal/dmarc"
	maildomain "github.com/Ferousco-dev/mailx/internal/domain"
	"github.com/Ferousco-dev/mailx/internal/humanauth"
	"github.com/Ferousco-dev/mailx/internal/observability"
	"github.com/Ferousco-dev/mailx/internal/spf"
	"github.com/Ferousco-dev/mailx/internal/webhook"
)

type routeServices struct {
	domains   *maildomain.Service
	webhooks  *webhook.Service
	dkim      *dkim.Service
	spf       *spf.Service
	dmarc     *dmarc.Service
	bimi      *bimi.Service
	metrics   *observability.Metrics
	abuse     *limits.AbuseControls
	feedback  *feedbackapi.FeedbackHandler // nil disables the ingestion route
	track     *tracker.TrackHandler        // nil disables /track routes
	humanAuth *humanauth.Service           // nil disables /v1/auth/* and /v1/orgs
	billing   *subscriptions.BillingConfig // nil disables /v1/billing/*
	// dashboardURL is the web app's address, for the CLI login link.
	dashboardURL string
	log          *slog.Logger
}

// newMux registers every /v1 route plus health checks. Handlers stay
// agnostic of HOW the tenant/scopes were determined — authenticateMiddleware
// is the only place that decision is made (see authmiddleware.go); each
// route separately declares the scope it requires via requireScope, since
// different routes need different permissions.
func newMux(h *emails.EmailHandler, authSvc authService, readiness func() error, extras ...routeServices) *http.ServeMux {
	mux := http.NewServeMux()
	domainService := maildomain.NewService(h.DB, maildomain.NewNetTXTResolver())
	box, _ := webhook.NewSecretBox(make([]byte, 32))
	webhookService, _ := webhook.NewService(h.DB, box, webhook.URLPolicy{})
	if len(extras) > 0 {
		if extras[0].domains != nil {
			domainService = extras[0].domains
		}
		if extras[0].webhooks != nil {
			webhookService = extras[0].webhooks
		}
	}
	if len(extras) > 0 && extras[0].dkim != nil {
		h.DKIM = extras[0].dkim
	}
	dkimHandler := &senders.DKIMHandler{Service: h.DKIM}
	suppressions := &blocklist.SuppressionHandler{DB: h.DB}
	if len(extras) > 0 {
		suppressions.Metrics = extras[0].metrics
	}
	spfHandler := &senders.SPFHandler{}
	dmarcHandler := &senders.DMARCHandler{}
	bimiHandler := &senders.BIMIHandler{}
	if len(extras) > 0 {
		spfHandler.Service = extras[0].spf
		dmarcHandler.Service = extras[0].dmarc
		bimiHandler.Service = extras[0].bimi
	}
	domains := senders.NewDomainHandler(domainService)
	domains.DB = h.DB
	webhooks := &eventhooks.WebhookHandler{Service: webhookService, DB: h.DB}

	v1 := http.NewServeMux()
	v1.HandleFunc("POST /v1/emails", requireScope(auth.ScopeEmailsSend)(h.HandleSend))
	v1.HandleFunc("POST /v1/emails/batch", requireScope(auth.ScopeEmailsSend)(h.HandleSendBatch))
	v1.HandleFunc("GET /v1/emails/{id}", requireScope(auth.ScopeEmailsRead)(h.HandleGet))
	v1.HandleFunc("GET /v1/emails", requireScope(auth.ScopeEmailsRead)(h.HandleList))
	usage := &subscriptions.UsageHandler{DB: h.DB}
	v1.HandleFunc("GET /v1/usage", requireScope(auth.ScopeEmailsRead)(usage.HandleUsage))
	cliLogout := &accounts.CLILoginHandler{DB: h.DB}
	v1.HandleFunc("POST /v1/cli/logout", cliLogout.HandleLogout)
	v1.HandleFunc("POST /v1/domains", requireScope(auth.ScopeDomainsWrite)(domains.HandleCreate))
	v1.HandleFunc("GET /v1/domains/{id}", requireScope(auth.ScopeDomainsRead)(domains.HandleGet))
	v1.HandleFunc("GET /v1/domains", requireScope(auth.ScopeDomainsRead)(domains.HandleList))
	v1.HandleFunc("POST /v1/domains/{id}/verify", requireScope(auth.ScopeDomainsWrite)(domains.HandleVerify))
	v1.HandleFunc("DELETE /v1/domains/{id}", requireScope(auth.ScopeDomainsWrite)(domains.HandleDelete))
	v1.HandleFunc("GET /v1/domains/{id}/dkim", requireScope(auth.ScopeDomainsRead)(dkimHandler.HandleStatus))
	v1.HandleFunc("POST /v1/domains/{id}/dkim", requireScope(auth.ScopeDomainsWrite)(dkimHandler.HandleCreate))
	v1.HandleFunc("POST /v1/domains/{id}/dkim/verify", requireScope(auth.ScopeDomainsWrite)(dkimHandler.HandleVerify))
	v1.HandleFunc("GET /v1/domains/{id}/spf", requireScope(auth.ScopeDomainsRead)(spfHandler.HandleGet))
	v1.HandleFunc("POST /v1/domains/{id}/spf/verify", requireScope(auth.ScopeDomainsWrite)(spfHandler.HandleVerify))
	v1.HandleFunc("GET /v1/domains/{id}/dmarc", requireScope(auth.ScopeDomainsRead)(dmarcHandler.HandleGet))
	v1.HandleFunc("POST /v1/domains/{id}/dmarc/verify", requireScope(auth.ScopeDomainsWrite)(dmarcHandler.HandleVerify))
	v1.HandleFunc("GET /v1/domains/{id}/bimi", requireScope(auth.ScopeDomainsRead)(bimiHandler.HandleGet))
	v1.HandleFunc("POST /v1/domains/{id}/bimi/verify", requireScope(auth.ScopeDomainsWrite)(bimiHandler.HandleVerify))
	broadcasts := &campaigns.BroadcastHandler{DB: h.DB, Now: func() time.Time { return time.Now().UTC() }}
	v1.HandleFunc("POST /v1/broadcasts", requireScope(auth.ScopeBroadcastsWrite)(broadcasts.HandleCreate))
	v1.HandleFunc("GET /v1/broadcasts", requireScope(auth.ScopeBroadcastsRead)(broadcasts.HandleList))
	v1.HandleFunc("GET /v1/broadcasts/{id}", requireScope(auth.ScopeBroadcastsRead)(broadcasts.HandleGet))
	v1.HandleFunc("GET /v1/broadcasts/{id}/recipients", requireScope(auth.ScopeBroadcastsRead)(broadcasts.HandleListRecipients))
	v1.HandleFunc("POST /v1/broadcasts/{id}/cancel", requireScope(auth.ScopeBroadcastsWrite)(broadcasts.HandleCancel))
	v1.HandleFunc("POST /v1/broadcasts/{id}/reschedule", requireScope(auth.ScopeBroadcastsWrite)(broadcasts.HandleReschedule))

	analytics := &insights.AnalyticsHandler{DB: h.DB, Now: func() time.Time { return time.Now().UTC() }}
	v1.HandleFunc("GET /v1/analytics/overview", requireScope(auth.ScopeAnalyticsRead)(analytics.HandleOverview))
	v1.HandleFunc("GET /v1/analytics/timeseries", requireScope(auth.ScopeAnalyticsRead)(analytics.HandleTimeseries))
	v1.HandleFunc("GET /v1/analytics/broadcasts/{id}", requireScope(auth.ScopeAnalyticsRead)(analytics.HandleBroadcast))
	v1.HandleFunc("GET /v1/analytics/domains", requireScope(auth.ScopeAnalyticsRead)(analytics.HandleDomains))

	audiences := &contactbook.AudienceHandler{DB: h.DB}
	v1.HandleFunc("POST /v1/audiences", requireScope(auth.ScopeAudiencesWrite)(audiences.HandleCreate))
	v1.HandleFunc("GET /v1/audiences", requireScope(auth.ScopeAudiencesRead)(audiences.HandleList))
	v1.HandleFunc("GET /v1/audiences/{id}", requireScope(auth.ScopeAudiencesRead)(audiences.HandleGet))
	v1.HandleFunc("PATCH /v1/audiences/{id}", requireScope(auth.ScopeAudiencesWrite)(audiences.HandleUpdate))
	topics := &contactbook.TopicHandler{DB: h.DB}
	v1.HandleFunc("POST /v1/topics", requireScope(auth.ScopeAudiencesWrite)(topics.HandleCreate))
	v1.HandleFunc("GET /v1/topics", requireScope(auth.ScopeAudiencesRead)(topics.HandleList))
	v1.HandleFunc("DELETE /v1/topics/{id}", requireScope(auth.ScopeAudiencesWrite)(topics.HandleDelete))
	v1.HandleFunc("POST /v1/topics/{id}/unsubscribes", requireScope(auth.ScopeAudiencesWrite)(topics.HandleUnsubscribe))
	v1.HandleFunc("GET /v1/topics/{id}/unsubscribes", requireScope(auth.ScopeAudiencesRead)(topics.HandleListUnsubscribes))
	v1.HandleFunc("DELETE /v1/topics/{id}/unsubscribes/{email}", requireScope(auth.ScopeAudiencesWrite)(topics.HandleResubscribe))
	v1.HandleFunc("DELETE /v1/audiences/{id}", requireScope(auth.ScopeAudiencesWrite)(audiences.HandleDelete))
	v1.HandleFunc("POST /v1/audiences/{id}/contacts", requireScope(auth.ScopeAudiencesWrite)(audiences.HandleAddMember))
	v1.HandleFunc("GET /v1/audiences/{id}/contacts", requireScope(auth.ScopeAudiencesRead)(audiences.HandleListMembers))
	v1.HandleFunc("DELETE /v1/audiences/{id}/contacts/{contact_id}", requireScope(auth.ScopeAudiencesWrite)(audiences.HandleRemoveMember))

	contacts := &contactbook.ContactHandler{DB: h.DB}
	v1.HandleFunc("POST /v1/contacts", requireScope(auth.ScopeContactsWrite)(contacts.HandleCreate))
	v1.HandleFunc("GET /v1/contacts", requireScope(auth.ScopeContactsRead)(contacts.HandleList))
	v1.HandleFunc("GET /v1/contacts/{id}", requireScope(auth.ScopeContactsRead)(contacts.HandleGet))
	v1.HandleFunc("PATCH /v1/contacts/{id}", requireScope(auth.ScopeContactsWrite)(contacts.HandleUpdate))
	v1.HandleFunc("DELETE /v1/contacts/{id}", requireScope(auth.ScopeContactsWrite)(contacts.HandleDelete))

	templates := &mailtemplates.TemplateHandler{DB: h.DB}
	v1.HandleFunc("POST /v1/templates", requireScope(auth.ScopeTemplatesWrite)(templates.HandleCreate))
	v1.HandleFunc("GET /v1/templates", requireScope(auth.ScopeTemplatesRead)(templates.HandleList))
	v1.HandleFunc("GET /v1/templates/{id}", requireScope(auth.ScopeTemplatesRead)(templates.HandleGet))
	v1.HandleFunc("PATCH /v1/templates/{id}", requireScope(auth.ScopeTemplatesWrite)(templates.HandleUpdate))
	v1.HandleFunc("DELETE /v1/templates/{id}", requireScope(auth.ScopeTemplatesWrite)(templates.HandleDelete))
	v1.HandleFunc("POST /v1/suppressions", requireScope(auth.ScopeSuppressionsWrite)(suppressions.HandleCreate))
	v1.HandleFunc("GET /v1/suppressions", requireScope(auth.ScopeSuppressionsRead)(suppressions.HandleList))
	v1.HandleFunc("GET /v1/suppressions/{id}", requireScope(auth.ScopeSuppressionsRead)(suppressions.HandleGet))
	v1.HandleFunc("DELETE /v1/suppressions/{id}", requireScope(auth.ScopeSuppressionsWrite)(suppressions.HandleDelete))
	v1.HandleFunc("POST /v1/webhooks", requireScope(auth.ScopeWebhooksWrite)(webhooks.HandleCreate))
	v1.HandleFunc("GET /v1/webhooks", requireScope(auth.ScopeWebhooksRead)(webhooks.HandleList))
	v1.HandleFunc("GET /v1/webhooks/{id}", requireScope(auth.ScopeWebhooksRead)(webhooks.HandleGet))
	v1.HandleFunc("DELETE /v1/webhooks/{id}", requireScope(auth.ScopeWebhooksWrite)(webhooks.HandleDelete))
	v1.HandleFunc("POST /v1/webhooks/{id}/rotate-secret", requireScope(auth.ScopeWebhooksWrite)(webhooks.HandleRotate))
	v1.HandleFunc("GET /v1/webhooks/{id}/deliveries", requireScope(auth.ScopeWebhooksRead)(webhooks.HandleDeliveries))
	v1.HandleFunc("GET /v1/events", requireAnyScope(auth.ScopeEmailsRead, auth.ScopeWebhooksRead)(webhooks.HandleEvents))

	var abuse *limits.AbuseControls
	if len(extras) > 0 {
		abuse = extras[0].abuse
	}
	// Order matters: authenticate first (the limiter needs the tenant and key),
	// then the request limiter, then the route. Unauthenticated requests are
	// rejected before they can touch a tenant bucket.
	var dash []dashboardAuth
	if len(extras) > 0 && extras[0].humanAuth != nil {
		dash = append(dash, extras[0].humanAuth) // web app sessions (DEC-265)
	}
	authenticated := httpx.Chain(httpx.RecordRoute(v1), authenticateMiddleware(authSvc, dash...), limits.RequestLimitMiddleware(abuse))
	mux.Handle("/v1/", authenticated)

	mux.HandleFunc("GET /health/live", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "live"})
	})
	mux.HandleFunc("GET /health/ready", func(w http.ResponseWriter, r *http.Request) {
		if err := readiness(); err != nil {
			// Raw dependency errors never reach clients; only bounded
			// component names (e.g. "postgres", "redis") do.
			body := map[string]any{"status": "not_ready"}
			var notReady *observability.NotReadyError
			if errors.As(err, &notReady) {
				body["failed"] = notReady.Failed
			}
			httpx.WriteJSON(w, http.StatusServiceUnavailable, body)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})

	if len(extras) > 0 && extras[0].humanAuth != nil {
		// Human/browser session endpoints: a clearly separate path prefix
		// (/v1/auth/*, /v1/orgs) and a clearly separate auth mechanism
		// (JWT, not API key) from the tenant-facing v1 mux above. Registered
		// directly on mux (not the "authenticated" chain) — ServeMux
		// prefers the more specific "/v1/auth/" and "/v1/orgs" patterns
		// over the "/v1/" catch-all, so these never pass through
		// authenticateMiddleware/requireScope.
		ha := &accounts.HumanAuthHandler{Svc: extras[0].humanAuth}
		// IP-keyed rate limit: this surface is unauthenticated by
		// definition (no tenant/API key exists yet), so it never passes
		// through requestLimitMiddleware above — see authIPLimitMiddleware's
		// doc for why that would otherwise leave password-guessing/
		// signup-flooding completely unthrottled.
		mux.Handle("POST /v1/auth/signup", httpx.Chain(http.HandlerFunc(ha.HandleSignup), limits.AuthIPLimitMiddleware(abuse)))
		mux.Handle("POST /v1/auth/login", httpx.Chain(http.HandlerFunc(ha.HandleLogin), limits.AuthIPLimitMiddleware(abuse)))
		mux.Handle("POST /v1/auth/refresh", httpx.Chain(http.HandlerFunc(ha.HandleRefresh), limits.AuthIPLimitMiddleware(abuse)))
		mux.HandleFunc("POST /v1/auth/logout", ha.HandleLogout)
		mux.Handle("POST /v1/auth/forgot-password", httpx.Chain(http.HandlerFunc(ha.HandleForgotPassword), limits.PasswordResetIPLimitMiddleware(abuse)))
		mux.Handle("POST /v1/auth/reset-password", httpx.Chain(http.HandlerFunc(ha.HandleResetPassword), limits.PasswordResetIPLimitMiddleware(abuse)))
		mux.Handle("POST /v1/auth/verify-email", httpx.Chain(http.HandlerFunc(ha.HandleVerifyEmail), limits.AuthIPLimitMiddleware(abuse)))
		mux.Handle("POST /v1/auth/resend-verification", httpx.Chain(http.HandlerFunc(ha.HandleResendVerification), limits.EmailVerificationResendIPLimitMiddleware(abuse)))
		mux.Handle("POST /v1/auth/cancel-deletion", httpx.Chain(http.HandlerFunc(ha.HandleCancelAccountDeletion), limits.AuthIPLimitMiddleware(abuse)))
		orgsAuthenticated := accounts.HumanAuthMiddleware(extras[0].humanAuth)
		accounts.RegisterMFAAndOAuthRoutes(mux, ha, orgsAuthenticated, abuse)
		mux.Handle("POST /v1/orgs", orgsAuthenticated(httpx.Chain(http.HandlerFunc(ha.HandleCreateOrg), limits.AuthIPLimitMiddleware(abuse))))
		mux.Handle("GET /v1/orgs", orgsAuthenticated(http.HandlerFunc(ha.HandleListOrgs)))
		// Owner-only, JWT-authenticated, then its own tighter per-human
		// bucket (see orgInviteLimitMiddleware's doc) — chained in that
		// order so the limiter always has a real human ID to key on.
		mux.Handle("POST /v1/orgs/{id}/invites", orgsAuthenticated(httpx.Chain(http.HandlerFunc(ha.HandleCreateInvite), limits.OrgInviteLimitMiddleware(abuse))))
		// Deliberately NOT behind orgsAuthenticated: the invitee may have no
		// account yet, so a bearer token here is optional — see
		// handleAcceptInvite's doc. Still rate-limited by IP
		// (orgInviteAcceptIPLimitMiddleware) since this route is public and
		// the no-account-yet path runs a full bcrypt hash per call.
		mux.Handle("POST /v1/orgs/invites/accept", httpx.Chain(http.HandlerFunc(ha.HandleAcceptInvite), limits.OrgInviteAcceptIPLimitMiddleware(abuse)))

		// Dashboard backend (v0.47 phase 3a, DEC-228..230): profile, org
		// detail, members, pending invites, and org-scoped analytics that
		// delegate to the same analyticsHandler the API-key routes use.
		dh := &accounts.DashboardHandler{DB: h.DB, Now: func() time.Time { return time.Now().UTC() }, RequireVerifiedEmail: extras[0].humanAuth.RequiresEmailVerification()}
		mux.Handle("GET /v1/me", orgsAuthenticated(http.HandlerFunc(dh.HandleGetMe)))
		mux.Handle("PATCH /v1/me", orgsAuthenticated(http.HandlerFunc(dh.HandlePatchMe)))
		mux.Handle("POST /v1/me/delete", orgsAuthenticated(httpx.Chain(http.HandlerFunc(ha.HandleRequestAccountDeletion), limits.AuthIPLimitMiddleware(abuse))))
		mux.Handle("PUT /v1/me/avatar", orgsAuthenticated(accounts.AvatarUploadLimitMiddleware(abuse)(http.HandlerFunc(dh.HandlePutAvatar))))
		mux.Handle("DELETE /v1/me/avatar", orgsAuthenticated(http.HandlerFunc(dh.HandleDeleteAvatar)))
		mux.Handle("GET /v1/avatars/{id}", http.HandlerFunc(dh.HandleGetAvatar))
		mux.Handle("GET /v1/orgs/{id}", orgsAuthenticated(http.HandlerFunc(dh.HandleGetOrg)))
		mux.Handle("PATCH /v1/orgs/{id}", orgsAuthenticated(http.HandlerFunc(dh.HandlePatchOrg)))
		mux.Handle("GET /v1/orgs/{id}/members", orgsAuthenticated(http.HandlerFunc(dh.HandleListMembers)))
		mux.Handle("DELETE /v1/orgs/{id}/members/{humanId}", orgsAuthenticated(http.HandlerFunc(dh.HandleRemoveMember)))
		mux.Handle("GET /v1/orgs/{id}/invites", orgsAuthenticated(http.HandlerFunc(dh.HandleListInvites)))
		mux.Handle("DELETE /v1/orgs/{id}/invites/{inviteId}", orgsAuthenticated(http.HandlerFunc(dh.HandleRevokeInvite)))
		mux.Handle("GET /v1/orgs/{id}/analytics/overview", orgsAuthenticated(dh.OrgAnalytics(analytics.HandleOverview)))
		mux.Handle("GET /v1/orgs/{id}/analytics/timeseries", orgsAuthenticated(dh.OrgAnalytics(analytics.HandleTimeseries)))
		// Org API-key management (DEC-241..243): the same auth.Service the
		// CLI uses; create/rotate additionally pass a per-human mint limit.
		if km, ok := authSvc.(accounts.APIKeyManager); ok {
			kh := &accounts.OrgAPIKeyHandler{Dash: dh, Keys: km}
			mux.Handle("POST /v1/orgs/{id}/api-keys", orgsAuthenticated(httpx.Chain(http.HandlerFunc(kh.HandleCreate), accounts.APIKeyMintLimitMiddleware(abuse))))
			mux.Handle("GET /v1/orgs/{id}/api-keys", orgsAuthenticated(http.HandlerFunc(kh.HandleList)))
			mux.Handle("POST /v1/orgs/{id}/api-keys/{keyId}/rotate", orgsAuthenticated(httpx.Chain(http.HandlerFunc(kh.HandleRotate), accounts.APIKeyMintLimitMiddleware(abuse))))
			mux.Handle("DELETE /v1/orgs/{id}/api-keys/{keyId}", orgsAuthenticated(http.HandlerFunc(kh.HandleRevoke)))

			// Browser login for the CLI (DEC-260). Start and poll are
			// public (the CLI has no credential yet) and IP rate limited;
			// viewing and answering a code needs a signed-in person.
			ch := &accounts.CLILoginHandler{DB: h.DB, Keys: km, DashboardURL: extras[0].dashboardURL, RequireVerifiedEmail: extras[0].humanAuth.RequiresEmailVerification()}
			mux.Handle("POST /v1/cli/login", httpx.Chain(http.HandlerFunc(ch.HandleStart), limits.AuthIPLimitMiddleware(abuse)))
			mux.Handle("POST /v1/cli/login/token", httpx.Chain(http.HandlerFunc(ch.HandleToken), limits.AuthIPLimitMiddleware(abuse)))
			mux.Handle("GET /v1/cli/login/{code}", orgsAuthenticated(http.HandlerFunc(ch.HandleGet)))
			// Approving mints a key at collection, so it draws from the
			// same per-human mint bucket as creating a key directly.
			mux.Handle("POST /v1/cli/login/{code}/approve", orgsAuthenticated(httpx.Chain(http.HandlerFunc(ch.HandleApprove), accounts.APIKeyMintLimitMiddleware(abuse))))
			mux.Handle("POST /v1/cli/login/{code}/deny", orgsAuthenticated(http.HandlerFunc(ch.HandleDeny)))
		}
	}
	if len(extras) > 0 && extras[0].billing != nil {
		lg := extras[0].log
		if lg == nil {
			lg = observability.Discard()
		}
		requireVerified := extras[0].humanAuth != nil && extras[0].humanAuth.RequiresEmailVerification()
		bh := &subscriptions.BillingHandler{DB: h.DB, Cfg: extras[0].billing, RequireEmailVerified: requireVerified, Now: func() time.Time { return time.Now().UTC() }, Log: lg}
		// Public: Paystack calls it directly. Authenticated solely by its
		// HMAC-SHA512 signature inside the handler (DEC-225).
		mux.HandleFunc("POST /v1/billing/webhook", bh.HandleWebhook)
		if extras[0].humanAuth != nil {
			billingAuthenticated := accounts.HumanAuthMiddleware(extras[0].humanAuth)
			mux.Handle("POST /v1/billing/checkout", billingAuthenticated(httpx.Chain(http.HandlerFunc(bh.HandleCheckout), limits.AuthIPLimitMiddleware(abuse))))
			mux.Handle("GET /v1/billing/subscription", billingAuthenticated(http.HandlerFunc(bh.HandleSubscription)))
			mux.Handle("PATCH /v1/billing/auto-renew", billingAuthenticated(http.HandlerFunc(bh.HandleAutoRenew)))
			mux.Handle("PATCH /v1/billing/auto-topup", billingAuthenticated(http.HandlerFunc(bh.HandleAutoTopUp)))
		}
	}
	if len(extras) > 0 && extras[0].feedback != nil {
		// Deliberately NOT under /v1 and NOT authenticateMiddleware: this is the
		// operator-only feedback ingestion boundary (see feedback_handler.go),
		// not a tenant-facing route.
		mux.HandleFunc("POST /internal/feedback", extras[0].feedback.HandleIngest)
	}
	if len(extras) > 0 && extras[0].track != nil {
		mux.Handle("GET /track/open/{token}", httpx.Chain(http.HandlerFunc(extras[0].track.HandleOpen), limits.TrackIPLimitMiddleware(abuse)))
		mux.Handle("GET /track/click/{token}", httpx.Chain(http.HandlerFunc(extras[0].track.HandleClick), limits.TrackIPLimitMiddleware(abuse)))
		mux.Handle("GET /unsubscribe/{token}", httpx.Chain(http.HandlerFunc(extras[0].track.HandleUnsubscribeGet), limits.TrackIPLimitMiddleware(abuse)))
		mux.Handle("POST /unsubscribe/{token}", httpx.Chain(http.HandlerFunc(extras[0].track.HandleUnsubscribePost), limits.TrackIPLimitMiddleware(abuse)))
	}
	mux.HandleFunc("GET /openapi.json", docs.ServeOpenAPI)
	mux.HandleFunc("GET /docs", docs.ServeDocs)

	return mux
}
