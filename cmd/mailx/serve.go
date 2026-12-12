package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api"
	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/broadcast"
	"github.com/Ferousco-dev/mailx/internal/buildinfo"
	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/delivery"
	"github.com/Ferousco-dev/mailx/internal/dispatch"
	"github.com/Ferousco-dev/mailx/internal/dns"
	"github.com/Ferousco-dev/mailx/internal/forget"
	"github.com/Ferousco-dev/mailx/internal/humanauth"
	"github.com/Ferousco-dev/mailx/internal/observability"
	"github.com/Ferousco-dev/mailx/internal/queue"
	"github.com/Ferousco-dev/mailx/internal/retry"
	"github.com/Ferousco-dev/mailx/internal/routing"
	"github.com/Ferousco-dev/mailx/internal/smtp"
	"github.com/Ferousco-dev/mailx/internal/storage"
	"github.com/Ferousco-dev/mailx/internal/transfer"
	"github.com/Ferousco-dev/mailx/internal/webhook"
	"github.com/Ferousco-dev/mailx/internal/worker"
)

// runFull starts the SMTP receiver alongside the v0.18 API/queue/worker
// pipeline when DATABASE_URL is configured, so `docker compose up` and
// plain local development get the whole system in one process. Without
// DATABASE_URL, MailX falls back to the original v0.1-v0.14 SMTP-only
// behavior (serve()) — DB/Redis are opt-in, not silently required.
func runFull() error {
	if os.Getenv("DATABASE_URL") == "" {
		return serve()
	}

	o, err := newObs()
	if err != nil {
		return err
	}
	slog.SetDefault(o.log)
	ctx, stop := notifyShutdown()
	defer stop()
	info := buildinfo.Get()
	o.log.Info("mailx_start", "http_addr", httpAddr(), "smtp_addr", smtpAddr(), "observability_addr", observabilityAddr(),
		"version", info.Version, "commit", info.Commit)
	defer o.log.Info("mailx_stop")

	db, err := openDatabase(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	warnDatabaseSettings(o, db)

	ident, err := loadSMTPIdentity()
	if err != nil {
		return err
	}
	o.log.Info("smtp_identity_configured", "public", ident.Public, "mode", identityMode(ident))

	abuse, err := openAbuseControls(o)
	if err != nil {
		return err
	}
	defer abuse.Close()

	q, err := openRedisQueue()
	if err != nil {
		return err
	}
	defer q.Close()

	store, err := storage.NewFileStore(storageRoot())
	if err != nil {
		return err
	}

	ready := readiness(db, q)
	o.metrics.SetQueueDepth(q.Depth)

	disp := dispatch.New(db, q, dispatch.WithOnError(o.errLogger("dispatch")),
		dispatch.WithLogger(o.log), dispatch.WithMetrics(o.metrics))
	pool, err := buildWorkerPool(q, store, db, o, ident, abuse)
	if err != nil {
		return err
	}
	authSvc := auth.NewService(db, apiKeyPepper())
	dkimSvc, err := buildDKIM(db, o)
	if err != nil {
		return err
	}
	spfSvc, err := buildSPF(db, o)
	if err != nil {
		return err
	}
	dmarcSvc, err := buildDMARC(db, dkimSvc, spfSvc, o)
	if err != nil {
		return err
	}
	bimiSvc, err := buildBIMI(db, dmarcSvc)
	if err != nil {
		return err
	}
	webhookRuntime, err := buildWebhookRuntime(db, o)
	if err != nil {
		return err
	}
	fbCfg, err := loadFeedbackConfig()
	if err != nil {
		return err
	}
	humanAuthOpts := []humanauth.Option{humanauth.WithDashboardBaseURL(dashboardBaseURL())}
	mailer := buildSystemMailer(api.NewSubmissionAcceptor(db, store, dkimSvc, abuse.apiControls(o), ident.Name()))
	if mailer != nil {
		humanAuthOpts = append(humanAuthOpts, humanauth.WithMailer(mailer))
	} else {
		o.log.Warn("system_mailer_disabled", "hint", "MAILX_SYSTEM_TENANT_ID/MAILX_SYSTEM_FROM_ADDRESS not set: password reset tokens will be created but no email will be sent")
	}
	oauthMFAOpts, err := buildOAuthMFAOptions(o.log.Info)
	if err != nil {
		return err
	}
	humanAuthOpts = append(humanAuthOpts, oauthMFAOpts...)
	humanAuthSvc, err := humanauth.NewService(db, jwtSecret(), humanAuthOpts...)
	if err != nil {
		return err
	}
	billingCfg, err := buildBillingConfig(db)
	if err != nil {
		return err
	}
	if billingCfg == nil {
		o.log.Info("billing_disabled", "hint", "MAILX_PAYSTACK_SECRET_KEY not set: billing routes off, plan limits not enforced")
	}
	apiServer, err := api.NewServer(api.Config{
		Addr: httpAddr(), DB: db, Store: store, Auth: authSvc,
		Webhooks: webhookRuntime.service, DKIM: dkimSvc, SPF: spfSvc, DMARC: dmarcSvc, BIMI: bimiSvc, MessageIDDomain: ident.Name(), Abuse: abuse.apiControls(o),
		TrackingSecret: trackingSecret(), TrackingBaseURL: os.Getenv("MAILX_TRACKING_BASE_URL"),
		Feedback:  fbCfg,
		HumanAuth: humanAuthSvc,
		Billing:   billingCfg,
		Ready:     ready.Check,
		Logger:    o.log, Metrics: o.metrics,
	})
	if err != nil {
		return err
	}
	// A typed-nil *ratelimit.Store must not be passed as the Limiter interface
	// (it would be non-nil as an interface): pass the untyped nil explicitly
	// when abuse controls are disabled.
	var broadcastLimiter broadcast.Limiter
	if abuse.Enabled {
		broadcastLimiter = abuse.Store
	}
	expander := broadcast.New(db, store, dkimSvc, broadcastLimiter, abuse.Policy, ident.Name(),
		broadcast.WithOnError(o.errLogger("broadcast")), broadcast.WithLogger(o.log), broadcast.WithMetrics(o.metrics))

	components := []component{
		o.logged("smtp", func(ctx context.Context) error { return runSMTPReceiver(ctx, store, o) }),
		o.logged("submission", func(ctx context.Context) error {
			return runSubmissionReceiver(ctx, db, store, dkimSvc, abuse.apiControls(o), authSvc, ident.Name(), o)
		}),
		o.logged("dispatch", disp.Run),
		o.logged("worker", pool.Run),
		o.logged("broadcast-expansion", expander.Run),
		o.logged("webhook-fanout", webhookRuntime.fanout.Run),
		o.logged("webhook-worker", webhookRuntime.workers.Run),
		o.logged("api", apiServer.Run),
		o.logged("idempotency-cleanup", func(ctx context.Context) error { return runIdempotencyCleanup(ctx, db, o) }),
		o.logged("retention-purge", func(ctx context.Context) error { return runRetentionPurge(ctx, db, store, o) }),
		o.logged("content-forget-sweep", func(ctx context.Context) error { return runForgetSweep(ctx, db, store, o) }),
	}
	if billingCfg != nil {
		var renewer *api.Renewer
		if mailer != nil { // never pass a typed-nil *systemMailer as humanauth.Mailer
			renewer = api.NewRenewer(db, billingCfg, mailer, o.log)
		} else {
			o.log.Warn("billing_renewal_disabled", "hint", "no system mailer: plan reminders and auto-renewal charges are off (a charge always requires a prior reminder)")
		}
		if billingCfg.AuthBox == nil {
			o.log.Warn("billing_auto_renew_unavailable", "hint", "MAILX_BILLING_MASTER_KEY not set: cards are not saved and auto-renewal cannot be enabled; reminders still sent")
		}
		components = append(components, o.logged("plan-lapse", func(ctx context.Context) error { return runPlanLapse(ctx, db, renewer, o) }))
	}
	if addr := observabilityAddr(); addr != "" {
		op := observability.NewServer(addr, observability.OperatorMux(o.metrics, ready))
		components = append(components, o.logged("observability", op.Run))
	}
	return runComponents(ctx, components...)
}

type webhookComponents struct {
	service *webhook.Service
	fanout  *webhook.FanOut
	workers *webhook.WorkerPool
}

func buildWebhookRuntime(db *database.DB, o obs) (webhookComponents, error) {
	key, err := webhook.DecodeMasterKey(os.Getenv("MAILX_WEBHOOK_MASTER_KEY"))
	if err != nil {
		return webhookComponents{}, err
	}
	box, err := webhook.NewSecretBox(key)
	if err != nil {
		return webhookComponents{}, err
	}
	allowInsecure := envBool("MAILX_WEBHOOK_ALLOW_INSECURE")
	policy := webhook.URLPolicy{AllowHTTP: allowInsecure, AllowPrivate: allowInsecure}
	service, err := webhook.NewService(db, box, policy)
	if err != nil {
		return webhookComponents{}, err
	}
	onError := o.errLogger("webhook")
	workers, err := webhook.NewWorkerPool(db, box, webhook.NewClient(policy), webhook.WorkerConfig{
		Workers: envInt("MAILX_WEBHOOK_WORKERS", 4), ClaimLease: 30 * time.Second,
	}, onError)
	if err != nil {
		return webhookComponents{}, err
	}
	service.WithLogger(o.log)
	workers.WithObservability(o.log, o.metrics)
	return webhookComponents{service: service, fanout: webhook.NewFanOut(db, onError), workers: workers}, nil
}

// idempotencyCleanupInterval/Batch are deliberately conservative: this
// deletes only already-expired rows (see database.DeleteExpiredIdempotencyKeys's
// doc — an in-progress row past its own expiry is abandoned, not active
// work), in small bounded batches, so it never competes meaningfully with
// request traffic even on a large table.
const (
	idempotencyCleanupInterval = 10 * time.Minute
	idempotencyCleanupBatch    = 1000
)

func runIdempotencyCleanup(ctx context.Context, db *database.DB, o obs) error {
	ticker := time.NewTicker(idempotencyCleanupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			n, err := db.DeleteExpiredIdempotencyKeys(ctx, time.Now().UTC(), idempotencyCleanupBatch)
			if err != nil {
				o.log.Warn("idempotency_cleanup_failed", "error", err.Error())
				continue
			}
			if n > 0 {
				o.log.Info("idempotency_cleanup", "removed", n)
			}
		}
	}
}

// forgetSweepInterval paces the deliver-and-forget safety sweep. The worker
// forgets content the moment an outcome is terminal; the sweep only catches
// what a crash or failed delete left behind, and runs once at startup so
// content from before v0.48 is forgotten on the first boot.
const forgetSweepInterval = 5 * time.Minute

func runForgetSweep(ctx context.Context, db *database.DB, store *storage.FileStore, o obs) error {
	forgetter, err := forget.New(store, db)
	if err != nil {
		return err
	}
	sweep := func() {
		n, err := forgetter.Sweep(ctx)
		if err != nil && ctx.Err() == nil {
			o.log.Warn("content_forget_sweep_failed", "forgotten", n, "error", err.Error())
			return
		}
		if n > 0 {
			o.log.Info("content_forget_sweep", "forgotten", n)
		}
	}
	sweep()
	ticker := time.NewTicker(forgetSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			sweep()
		}
	}
}

// retentionPurgeInterval is hourly, not minutes like idempotency cleanup:
// retention windows are measured in days, so an hourly cadence is already
// far more granular than the feature needs, and a slower cadence keeps the
// (larger, cross-table) purge query from competing with request traffic.
const retentionPurgeInterval = time.Hour

func runRetentionPurge(ctx context.Context, db *database.DB, store *storage.FileStore, o obs) error {
	ticker := time.NewTicker(retentionPurgeInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			// deleteDisk runs BEFORE each id's database row is deleted (see
			// database.PurgeExpiredMessages' doc): an id whose disk cleanup
			// fails here is simply skipped this cycle and retried, disk and
			// DB together, on the next tick - never leaves an orphaned
			// on-disk file with no DB row to find it by.
			deleteDisk := func(id string) error {
				if err := store.Delete(id); err != nil {
					o.log.Warn("retention_purge_disk_cleanup_failed", "message_id", id, "error", err.Error())
					return err
				}
				return nil
			}
			ids, err := db.PurgeExpiredMessages(ctx, deleteDisk)
			if err != nil {
				o.log.Warn("retention_purge_failed", "error", err.Error())
				continue
			}
			if len(ids) > 0 {
				o.log.Info("retention_purge", "purged", len(ids))
			}
		}
	}
}

type component struct {
	name string
	run  func(context.Context) error
}

// runComponents stops the whole process when one component fails or exits
// unexpectedly. Waiting for all goroutines before observing errors would
// otherwise leave the dispatcher and workers running after a listener fails.
func runComponents(ctx context.Context, components ...component) error {
	if len(components) == 0 {
		return errors.New("mailx: no components configured")
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, len(components))
	var wg sync.WaitGroup
	for _, c := range components {
		wg.Add(1)
		go func(c component) {
			defer wg.Done()
			err := c.run(runCtx)
			if err != nil {
				errs <- fmt.Errorf("%s: %w", c.name, err)
			} else if runCtx.Err() == nil {
				errs <- fmt.Errorf("%s: exited unexpectedly", c.name)
			}
		}(c)
	}

	var all []error
	select {
	case <-ctx.Done():
	case err := <-errs:
		all = append(all, err)
	}
	cancel()
	wg.Wait()
	close(errs)
	for err := range errs {
		all = append(all, err)
	}
	return errors.Join(all...)
}

func openDatabase(ctx context.Context) (*database.DB, error) {
	dsn := os.Getenv("DATABASE_URL")
	db, err := database.Open(ctx, database.Config{DSN: dsn})
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := db.Migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return db, nil
}

// apiKeyPepper loads the optional HMAC pepper for API-key verifier
// hashing (see internal/auth's package doc for exactly what it does and
// does not protect against). Unset is a valid, documented local-dev
// choice — MailX does not refuse to start without one, but never invents
// a default value, since a "default pepper" baked into the binary would
// protect nothing a public source repository can't also read.
func apiKeyPepper() []byte {
	if p := os.Getenv("MAILX_API_KEY_PEPPER"); p != "" {
		return []byte(p)
	}
	slog.Warn("api_key_pepper_not_set", "detail", "API key verifiers are unkeyed SHA-256; fine for local development, set MAILX_API_KEY_PEPPER before handling real credentials")
	return nil
}

// jwtSecret follows apiKeyPepper's convention: read from an env var,
// warn-and-fall-back for local development. Unlike the pepper, a human
// JWT cannot sign with an empty secret, so the fallback is a random
// per-process secret (invalidates all sessions on restart) rather than
// no keying at all.
func jwtSecret() []byte {
	if s := os.Getenv("MAILX_JWT_SECRET"); s != "" {
		return []byte(s)
	}
	slog.Warn("jwt_secret_not_set", "detail", "MAILX_JWT_SECRET not set; using an ephemeral per-process secret, which invalidates all human sessions on restart. Set MAILX_JWT_SECRET before handling real accounts.")
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("jwt secret fallback: %v", err))
	}
	return b
}

func trackingSecret() []byte {
	if s := os.Getenv("MAILX_TRACKING_SECRET"); s != "" {
		return []byte(s)
	}
	return nil
}

func openRedisQueue() (*queue.RedisQueue, error) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}
	capacity := envInt("MAILX_QUEUE_CAPACITY", 1000)
	lease := envDuration("MAILX_CLAIM_LEASE", 2*time.Minute)
	q, err := queue.NewRedisQueue(queue.RedisConfig{
		Addr: addr, Namespace: "mailx", Capacity: capacity, ClaimLease: lease,
	})
	if err != nil {
		return nil, fmt.Errorf("open redis queue: %w", err)
	}
	return q, nil
}

// engineConfig is the production delivery configuration: direct MX delivery
// unless a trusted relay was explicitly configured.
func engineConfig(relay *delivery.Relay) delivery.Config {
	cfg := delivery.DefaultConfig()
	cfg.Relay = relay
	return cfg
}

func buildWorkerPool(q queue.Queue, store *storage.FileStore, db *database.DB, o obs, ident smtpID, abuse *abuseRuntime) (*worker.Pool, error) {
	tlsCfg, err := outboundTLS(o)
	if err != nil {
		return nil, err
	}
	o.log.Info("smtp_tls_configured", "policy", tlsCfg.Policy.String(), "extra_roots", tlsCfg.RootCAs != nil)
	relay, err := outboundRelay()
	if err != nil {
		return nil, err
	}
	transport := "direct"
	if relay != nil {
		transport = "relay"
	}
	o.log.Info("smtp_transport_configured", "transport", transport, "auth", relay != nil && relay.Auth != nil)
	if relay != nil && !ident.Public {
		o.log.Warn("smtp_identity_local_with_relay", "hint", "set MAILX_SMTP_HOSTNAME so EHLO, Message-ID and bounce identity are public")
	}
	clientCfg := smtp.ClientConfig{Identity: ident.Name(), TLS: tlsCfg}
	if o.metrics != nil {
		clientCfg.AuthObserver = o.metrics
	}
	client, err := smtp.NewClient(clientCfg)
	if err != nil {
		return nil, err
	}
	svc, err := transfer.NewService(client)
	if err != nil {
		return nil, err
	}
	engine, err := delivery.NewEngine(dns.NewResolver(), svc, engineConfig(relay))
	if err != nil {
		return nil, err
	}
	router, err := buildRouter(db, engine, relay != nil, tlsCfg, o.metrics)
	if err != nil {
		return nil, err
	}
	backoff := retry.DefaultBackoffPolicy()
	backoff.JitterPercent = abuse.retryJitter()
	coordinator, err := retry.NewCoordinator(router, backoff, retry.DefaultAttemptLimit())
	if err != nil {
		return nil, err
	}

	workers := envInt("MAILX_WORKERS", 4)
	forgetter, err := forget.New(store, db)
	if err != nil {
		return nil, err
	}
	opts := append([]worker.Option{worker.WithOnError(o.errLogger("worker")), worker.WithLogger(o.log), worker.WithMetrics(o.metrics), worker.WithForgetter(forgetter)}, abuse.workerOptions()...)
	pool, err := worker.NewPool(q, store, coordinator, databaseOutcomeStore{db: db, metrics: o.metrics, router: router}, worker.Config{Workers: workers, ReportingMTA: ident.Name()}, opts...)
	if err != nil {
		return nil, err
	}
	return pool, nil
}

// buildRouter builds the v0.39 sending-pool dispatch layer once at startup
// from current pool/member config: one delivery.Engine per enabled-or-not
// direct member (its own EHLO identity and, if configured, dial-source IP;
// disabled members still get an Engine here — the enabled/pool-enabled kill
// switch is enforced earlier, in worker.holdIfMemberDisabled, never here),
// and a shared alias to the existing base engine for every relay member
// (relay members carry no separate identity — see database.SendingPoolMember's
// doc). base becomes both the legacy (MemberID=="") and the unknown-member
// fallback target. This is process-local: an operator's pool/member change
// via the CLI takes effect on the next server restart, not live.
func buildRouter(db *database.DB, base *delivery.Engine, relayConfigured bool, tlsCfg smtp.TLSConfig, metrics *observability.Metrics) (*routing.Router, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pools, err := db.ListSendingPools(ctx)
	if err != nil {
		return nil, fmt.Errorf("build sending pool router: list pools: %w", err)
	}
	members := make(map[string]routing.MemberRoute)
	for _, p := range pools {
		poolMembers, err := db.ListSendingPoolMembers(ctx, p.ID)
		if err != nil {
			return nil, fmt.Errorf("build sending pool router: list members of pool %s: %w", p.ID, err)
		}
		for _, m := range poolMembers {
			switch m.Kind {
			case database.SendingPoolMemberRelay:
				// A relay member means "use the process's single configured
				// relay" — base only actually IS a relay engine when one is
				// configured. Mapping it to base unconditionally would let a
				// relay member silently perform direct MX delivery on a
				// process running in direct mode, contradicting the
				// operator's declared intent. Omitted here, it becomes an
				// "unknown member" at dispatch time (see routing.Router),
				// which holds/retries rather than sending wrong.
				if !relayConfigured {
					slog.Warn("sending_pool_member_relay_without_relay_configured", "member_id", m.ID, "pool_id", p.ID,
						"detail", "this process has no MAILX_RELAY_* configured; this relay member will never be selected as a Router target")
					continue
				}
				members[m.ID] = routing.MemberRoute{Deliver: base, Kind: string(m.Kind)}
			case database.SendingPoolMemberDirect:
				if m.Hostname == nil || *m.Hostname == "" {
					slog.Warn("sending_pool_member_missing_hostname", "member_id", m.ID, "pool_id", p.ID, "detail", "direct member has no hostname; it will never be selected as a Router target with a usable identity")
					continue
				}
				clientCfg := smtp.ClientConfig{Identity: *m.Hostname, TLS: tlsCfg}
				if metrics != nil {
					clientCfg.AuthObserver = metrics
				}
				var sourceIP string
				if m.SourceIP != nil && *m.SourceIP != "" {
					ip := net.ParseIP(*m.SourceIP)
					if ip == nil {
						slog.Warn("sending_pool_member_invalid_source_ip", "member_id", m.ID, "pool_id", p.ID, "source_ip", *m.SourceIP)
					} else {
						clientCfg.SourceIP = ip
						sourceIP = *m.SourceIP
					}
				}
				client, err := smtp.NewClient(clientCfg)
				if err != nil {
					return nil, fmt.Errorf("build sending pool router: member %s: %w", m.ID, err)
				}
				svc, err := transfer.NewService(client)
				if err != nil {
					return nil, fmt.Errorf("build sending pool router: member %s: %w", m.ID, err)
				}
				// Direct members always dial MX directly — a member's whole
				// purpose is choosing among direct-delivery identities, never
				// the global relay, which relay-kind members already cover.
				engine, err := delivery.NewEngine(dns.NewResolver(), svc, engineConfig(nil))
				if err != nil {
					return nil, fmt.Errorf("build sending pool router: member %s: %w", m.ID, err)
				}
				members[m.ID] = routing.MemberRoute{Deliver: engine, Kind: string(m.Kind), Hostname: *m.Hostname, SourceIP: sourceIP}
			default:
				return nil, fmt.Errorf("build sending pool router: member %s: unrecognized kind %q", m.ID, m.Kind)
			}
		}
	}
	return routing.NewRouter(base, members)
}

func httpAddr() string {
	if a := os.Getenv("MAILX_HTTP_ADDR"); a != "" {
		return a
	}
	return ":8080"
}

func envInt(key string, def int) int {
	if raw := os.Getenv(key); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if raw := os.Getenv(key); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return def
}

func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// identityMode names the bounded identity mode for logs (never the hostname).
func identityMode(i smtpID) string {
	if i.Public {
		return "public"
	}
	return "local"
}
