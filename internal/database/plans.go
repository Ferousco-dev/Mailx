package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Ferousco-dev/mailx/internal/billing"
	"github.com/jackc/pgx/v5"
)

// ErrPlanLimit is returned (wrapped, with a human-readable reason) when an
// action would exceed the tenant's billing-plan limits. Only ever returned
// while plan enforcement is enabled.
var ErrPlanLimit = errors.New("plan limit reached")

func planLimitf(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrPlanLimit}, args...)...)
}

// EnablePlanEnforcement turns on billing-plan limits for every enforcement
// point (DEC-221). cmd/mailx calls it only when MAILX_PAYSTACK_SECRET_KEY is
// configured; it is never turned off at runtime.
func (db *DB) EnablePlanEnforcement() { db.planEnforcement.Store(true) }

// PlanEnforcementEnabled reports whether plan limits apply.
func (db *DB) PlanEnforcementEnabled() bool { return db.planEnforcement.Load() }

// TenantPlan is a tenant's billing state.
type TenantPlan struct {
	Plan                 string
	Status               string
	CurrentPeriodEnd     *time.Time
	PaystackCustomerCode *string
	// CreditEmails is the prepaid balance in emails (DEC-259).
	CreditEmails int64
}

// GetTenantPlan returns tenantID's billing state (ErrNotFound if absent).
func (db *DB) GetTenantPlan(ctx context.Context, tenantID string) (TenantPlan, error) {
	var p TenantPlan
	err := db.pool.QueryRow(ctx,
		`SELECT plan, plan_status, plan_current_period_end, paystack_customer_code, credit_emails FROM tenants WHERE id = $1`, tenantID,
	).Scan(&p.Plan, &p.Status, &p.CurrentPeriodEnd, &p.PaystackCustomerCode, &p.CreditEmails)
	if err != nil {
		return TenantPlan{}, normalizeErr(err)
	}
	return p, nil
}

// enforcedPlan returns the tenant's plan and true when enforcement is on,
// or (zero, false) without touching the database when it is off.
func (db *DB) enforcedPlan(ctx context.Context, tenantID string) (billing.Plan, bool, error) {
	if !db.PlanEnforcementEnabled() {
		return billing.Plan{}, false, nil
	}
	tp, err := db.GetTenantPlan(ctx, tenantID)
	if err != nil {
		return billing.Plan{}, false, fmt.Errorf("database: tenant plan: %w", err)
	}
	return billing.PlanFor(tp.Plan), true, nil
}

// utcDay is today's UTC calendar date in SQL, matching the free allowance
// and Retry-After (SecondsUntilUTCMidnight).
const utcDay = `(now() AT TIME ZONE 'UTC')::date`

// Usage is a tenant's sending allowance for today (DEC-259).
type Usage struct {
	Metered      bool // false when plans are not enforced (self-hosted)
	Plan         string
	CreditEmails int64
	UsedToday    int64 // recipients accepted today (UTC)
	FreeDaily    int64
	DailyCap     int64 // safety cap on recipients per day
}

// GetUsage reports tenantID's balance and today's usage.
func (db *DB) GetUsage(ctx context.Context, tenantID string) (Usage, error) {
	u := Usage{Metered: db.PlanEnforcementEnabled(), FreeDaily: billing.FreeDailyEmails}
	err := db.pool.QueryRow(ctx, `
		SELECT t.plan, t.credit_emails, COALESCE(u.recipients, 0)
		FROM tenants t
		LEFT JOIN tenant_daily_usage u ON u.tenant_id = t.id AND u.day = `+utcDay+`
		WHERE t.id = $1`, tenantID).Scan(&u.Plan, &u.CreditEmails, &u.UsedToday)
	if err != nil {
		return Usage{}, normalizeErr(err)
	}
	u.DailyCap = int64(billing.PlanFor(u.Plan).DailySends)
	return u, nil
}

// paidRecipients is how many of adding recipients fall past the free
// allowance once usedBefore recipients were already accepted today.
func paidRecipients(usedBefore, adding int64) int64 {
	over := usedBefore + adding - billing.FreeDailyEmails
	switch {
	case over <= 0:
		return 0
	case over > adding:
		return adding
	default:
		return over
	}
}

// CheckDailySendLimit is the early, cheap refusal for a send of adding
// recipients: past the plan's daily cap, or past the free allowance without
// enough credit. It is a check, not a reservation; the authoritative charge
// is chargeSend inside InsertMessage's transaction (DEC-259).
func (db *DB) CheckDailySendLimit(ctx context.Context, tenantID string, adding int) error {
	if !db.PlanEnforcementEnabled() {
		return nil
	}
	u, err := db.GetUsage(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("database: tenant usage: %w", err)
	}
	return usageLimit(u.Plan, u.UsedToday, int64(adding), u.CreditEmails)
}

func usageLimit(plan string, usedBefore, adding, credits int64) error {
	p := billing.PlanFor(plan)
	if p.DailySends != billing.Unlimited && usedBefore+adding > int64(p.DailySends) {
		if p.ID == billing.PlanFree {
			return planLimitf("today's %d free emails are used; top up to send more today", billing.FreeDailyEmails)
		}
		return planLimitf("the %s plan allows %d emails per day", p.ID, p.DailySends)
	}
	if billing.IsPaid(p.ID) { // a paid monthly period covers sending (DEC-264)
		return nil
	}
	if paid := paidRecipients(usedBefore, adding); paid > credits {
		return planLimitf("today's %d free emails are used and the balance has %d emails left; top up to send more today", billing.FreeDailyEmails, credits)
	}
	return nil
}

// chargeSend records n accepted recipients for today and takes credits for
// any past the free allowance, inside the caller's transaction, so a send
// that is not recorded is never charged and two sends cannot spend the same
// credit. It is the last write of InsertMessage to keep the tenant-day and
// tenant row locks short. Inert when plans are not enforced.
func (db *DB) chargeSend(ctx context.Context, tx pgx.Tx, tenantID string, n int) error {
	if !db.PlanEnforcementEnabled() || n <= 0 {
		return nil
	}
	var total int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO tenant_daily_usage (tenant_id, day, recipients) VALUES ($1, `+utcDay+`, $2)
		ON CONFLICT (tenant_id, day) DO UPDATE SET recipients = tenant_daily_usage.recipients + EXCLUDED.recipients
		RETURNING recipients`, tenantID, n).Scan(&total); err != nil {
		return fmt.Errorf("database: record daily usage: %w", normalizeErr(err))
	}
	var plan string
	var credits int64
	if err := tx.QueryRow(ctx, `SELECT plan, credit_emails FROM tenants WHERE id = $1`, tenantID).Scan(&plan, &credits); err != nil {
		return fmt.Errorf("database: tenant plan for charge: %w", normalizeErr(err))
	}
	before := total - int64(n)
	if err := usageLimit(plan, before, int64(n), credits); err != nil {
		return err
	}
	paid := paidRecipients(before, int64(n))
	if paid == 0 || billing.IsPaid(plan) {
		return nil
	}
	tag, err := tx.Exec(ctx, `UPDATE tenants SET credit_emails = credit_emails - $2 WHERE id = $1 AND credit_emails >= $2`, tenantID, paid)
	if err != nil {
		return fmt.Errorf("database: take credits: %w", normalizeErr(err))
	}
	if tag.RowsAffected() == 0 { // spent by a concurrent send since the read above
		return planLimitf("the balance is too low for this email; top up to send more today")
	}
	return nil
}

// TopUp is a verified Paystack payment that buys credits.
type TopUp struct {
	Reference    string
	TenantID     string
	AmountCents  int64
	Currency     string
	CustomerCode string
}

// ApplyTopUp adds the credits a payment bought and moves the tenant to pay
// as you go, atomically with recording the reference (a replay is
// ErrPaymentAlreadyApplied and changes nothing).
func (db *DB) ApplyTopUp(ctx context.Context, t TopUp) error {
	if t.AmountCents < billing.MinTopUpCents || t.AmountCents > billing.MaxTopUpCents {
		return fmt.Errorf("database: top-up of %d cents is out of range", t.AmountCents)
	}
	credits := billing.CreditsFor(t.AmountCents)
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("database: begin top-up: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var customer *string
	if t.CustomerCode != "" {
		customer = &t.CustomerCode
	}
	tag, err := tx.Exec(ctx, `
		UPDATE tenants SET plan = 'payg', plan_status = 'active',
		       plan_current_period_end = NULL,
		       credit_emails = credit_emails + $2,
		       paystack_customer_code = COALESCE($3, paystack_customer_code)
		WHERE id = $1`, t.TenantID, credits, customer)
	if err != nil {
		return fmt.Errorf("database: apply top-up: %w", normalizeErr(err))
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	tag, err = tx.Exec(ctx, `
		INSERT INTO billing_payments (reference, tenant_id, plan, amount, currency, credits)
		VALUES ($1, $2, 'payg', $3, $4, $5) ON CONFLICT (reference) DO NOTHING`,
		t.Reference, t.TenantID, t.AmountCents, t.Currency, credits)
	if err != nil {
		return fmt.Errorf("database: record top-up: %w", normalizeErr(err))
	}
	if tag.RowsAffected() == 0 {
		return ErrPaymentAlreadyApplied // rollback also undoes the credits
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("database: commit top-up: %w", normalizeErr(err))
	}
	return nil
}

// CheckDomainLimit refuses when the tenant already has its plan's number of
// (non-deleted) domains.
func (db *DB) CheckDomainLimit(ctx context.Context, tenantID string) error {
	plan, on, err := db.enforcedPlan(ctx, tenantID)
	if err != nil || !on || plan.Domains == billing.Unlimited {
		return err
	}
	var n int
	err = db.pool.QueryRow(ctx, `
		SELECT count(*) FROM (
			SELECT 1 FROM domains WHERE tenant_id = $1 AND deleted_at IS NULL LIMIT $2
		) s`, tenantID, plan.Domains).Scan(&n)
	if err != nil {
		return fmt.Errorf("database: count domains: %w", normalizeErr(err))
	}
	if !billing.Within(n, plan.Domains) {
		return planLimitf("the %s plan allows %d sending domains", plan.ID, plan.Domains)
	}
	return nil
}

// CheckMemberLimit is the early (invite-send time) member-cap check. The
// authoritative, race-free check runs inside the accept transactions
// (lockMemberCap); see DEC-223.
func (db *DB) CheckMemberLimit(ctx context.Context, tenantID string) error {
	plan, on, err := db.enforcedPlan(ctx, tenantID)
	if err != nil || !on || plan.Members == billing.Unlimited {
		return err
	}
	var n int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM tenant_members WHERE tenant_id = $1`, tenantID).Scan(&n); err != nil {
		return fmt.Errorf("database: count members: %w", normalizeErr(err))
	}
	if !billing.Within(n, plan.Members) {
		return planLimitf("the %s plan allows %d team members", plan.ID, plan.Members)
	}
	return nil
}

// lockMemberCap runs inside an accept transaction before a tenant_members
// insert. It locks the tenant row (SELECT ... FOR UPDATE), so concurrent
// accepts for the same tenant serialize and cannot both pass the count, then
// refuses if humanID is not already a member and the org is at its cap.
func (db *DB) lockMemberCap(ctx context.Context, tx pgx.Tx, tenantID, humanID string) error {
	if !db.PlanEnforcementEnabled() {
		return nil
	}
	var planID string
	if err := tx.QueryRow(ctx, `SELECT plan FROM tenants WHERE id = $1 FOR UPDATE`, tenantID).Scan(&planID); err != nil {
		return fmt.Errorf("database: lock tenant for member cap: %w", normalizeErr(err))
	}
	plan := billing.PlanFor(planID)
	if plan.Members == billing.Unlimited {
		return nil
	}
	var n int
	var already bool
	if err := tx.QueryRow(ctx, `
		SELECT count(*), coalesce(bool_or(human_id = $2), false) FROM tenant_members WHERE tenant_id = $1`,
		tenantID, humanID).Scan(&n, &already); err != nil {
		return fmt.Errorf("database: count members: %w", normalizeErr(err))
	}
	if already {
		return nil
	}
	if !billing.Within(n, plan.Members) {
		return planLimitf("the %s plan allows %d team members", plan.ID, plan.Members)
	}
	return nil
}

// CheckWebhookLimit refuses when the tenant already has its plan's number of
// active (not disabled) webhook endpoints. It is the early refusal; the
// insert enforces the cap again under a tenant lock (lockWebhookSlot).
func (db *DB) CheckWebhookLimit(ctx context.Context, tenantID string) error {
	plan, on, err := db.enforcedPlan(ctx, tenantID)
	if err != nil || !on || plan.WebhookEndpoints == billing.Unlimited {
		return err
	}
	var n int
	err = db.pool.QueryRow(ctx, `
		SELECT count(*) FROM (
			SELECT 1 FROM webhook_subscriptions WHERE tenant_id = $1 AND disabled_at IS NULL LIMIT $2
		) s`, tenantID, plan.WebhookEndpoints).Scan(&n)
	if err != nil {
		return fmt.Errorf("database: count webhook endpoints: %w", normalizeErr(err))
	}
	if !billing.Within(n, plan.WebhookEndpoints) {
		return planLimitf("the %s plan allows %d webhook endpoint(s)", plan.ID, plan.WebhookEndpoints)
	}
	return nil
}

// CheckFeature refuses when the tenant's plan has the feature disabled.
// feature is "broadcasts" or "webhooks".
func (db *DB) CheckFeature(ctx context.Context, tenantID, feature string) error {
	plan, on, err := db.enforcedPlan(ctx, tenantID)
	if err != nil || !on {
		return err
	}
	var allowed bool
	switch feature {
	case "broadcasts":
		allowed = plan.Broadcasts
	case "webhooks":
		allowed = plan.Webhooks
	default:
		return fmt.Errorf("database: unknown plan feature %q", feature)
	}
	if !allowed {
		return planLimitf("%s are not available on the %s plan", feature, plan.ID)
	}
	return nil
}

// IsTenantMember reports whether humanID belongs to tenantID in any role.
func (db *DB) IsTenantMember(ctx context.Context, tenantID, humanID string) (bool, error) {
	var ok bool
	err := db.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM tenant_members WHERE tenant_id = $1 AND human_id = $2)`, tenantID, humanID,
	).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("database: is tenant member: %w", normalizeErr(err))
	}
	return ok, nil
}

// ErrPaymentAlreadyApplied means this Paystack reference was already applied
// (a webhook replay or Paystack retry); nothing changed.
var ErrPaymentAlreadyApplied = errors.New("database: payment already applied")

// Payment is one verified Paystack charge to apply.
type Payment struct {
	Reference    string
	TenantID     string
	Plan         string
	Amount       int64
	Currency     string
	CustomerCode string
}

// ApplyPlanPayment atomically records the payment reference (primary key:
// a replay is ErrPaymentAlreadyApplied) and extends the tenant's plan by
// period. ErrNotFound if the tenant does not exist.
//
// A renewal of the SAME plan while still active extends from the LATER of
// now and the current plan_current_period_end, rather than overwriting it
// from now - otherwise an owner renewing a few days early would simply
// lose those remaining paid days (CodeRabbit, PR #24). A plan CHANGE
// (upgrade/downgrade) or a renewal after the plan had already lapsed
// starts a fresh period from now instead: carrying over remaining time
// priced under a DIFFERENT plan has no well-defined meaning here.
func (db *DB) ApplyPlanPayment(ctx context.Context, p Payment, period time.Duration) error {
	if !billing.IsPaid(p.Plan) {
		return fmt.Errorf("database: plan %q is not purchasable", p.Plan)
	}
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("database: begin apply payment: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var customer *string
	if p.CustomerCode != "" {
		customer = &p.CustomerCode
	}
	// A tenant already on pay as you go keeps it: a late monthly payment
	// (a renewal settled after a top-up) becomes balance instead of putting
	// them back on an expiring plan (DEC-264). Every SET reads the old row.
	credits := billing.CreditsFor(p.Amount)
	var granted int64
	err = tx.QueryRow(ctx, `
		UPDATE tenants SET
		       plan = CASE WHEN plan = 'payg' THEN plan ELSE $2 END,
		       plan_status = 'active',
		       plan_current_period_end = CASE WHEN plan = 'payg' THEN NULL ELSE GREATEST(now(),
		           CASE WHEN plan = $2 AND plan_status = 'active' AND plan_current_period_end > now()
		                THEN plan_current_period_end ELSE now() END
		       ) + make_interval(secs => $3) END,
		       credit_emails = credit_emails + CASE WHEN plan = 'payg' THEN $5::bigint ELSE 0 END,
		       paystack_customer_code = COALESCE($4, paystack_customer_code)
		WHERE id = $1
		RETURNING CASE WHEN plan = 'payg' THEN $5::bigint ELSE 0 END`,
		p.TenantID, p.Plan, period.Seconds(), customer, credits).Scan(&granted)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("database: apply plan: %w", normalizeErr(err))
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO billing_payments (reference, tenant_id, plan, amount, currency, credits)
		VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (reference) DO NOTHING`,
		p.Reference, p.TenantID, p.Plan, p.Amount, p.Currency, granted)
	if err != nil {
		return fmt.Errorf("database: record payment: %w", normalizeErr(err))
	}
	if tag.RowsAffected() == 0 {
		return ErrPaymentAlreadyApplied // rollback also undoes the UPDATE above
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("database: commit apply payment: %w", normalizeErr(err))
	}
	return nil
}

// DowngradeLapsedPlans moves every paid tenant whose period ended before now
// back to free with status 'lapsed', returning how many changed. Opt-in
// auto-renewal (api.Renewer) runs before this each pass; a tenant whose
// renewal did not succeed by period end lapses here like any other.
//
// Before clearing plan, it PINS retention_days explicitly to the lapsing
// plan's own window (COALESCE: only when the tenant has no existing
// explicit override, which always wins per this column's normal
// convention). Without this, a tenant that had retention_days = NULL
// (relying on their paid plan's 30/90-day default) would silently drop to
// Free's 7-day default the instant they lapse, and the next
// retention-purge run would irreversibly hard-delete anything between 7
// days and their old window (data-loss finding, PR #24 review) - a
// renewal running even one hour late would be enough to trigger it.
// Pinning the window here means a lapse only ever changes billing state,
// never retention behavior.
func (db *DB) DowngradeLapsedPlans(ctx context.Context, now time.Time) (int64, error) {
	tag, err := db.pool.Exec(ctx, `
		UPDATE tenants SET
		       retention_days = COALESCE(retention_days, $2::int),
		       plan = 'free', plan_status = 'lapsed'
		WHERE plan NOT IN ('free', 'payg') AND plan_current_period_end < $1`, now, billing.PlanFor(billing.PlanPro).RetentionDays)
	if err != nil {
		return 0, fmt.Errorf("database: downgrade lapsed plans: %w", normalizeErr(err))
	}
	return tag.RowsAffected(), nil
}
