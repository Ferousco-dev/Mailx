package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Ferousco-dev/mailx/internal/billing"
)

// Automatic top-up (DEC-285). Opt-in, off by default, owner-only. The rule
// "when the balance falls below X, add Y, at most Z in 30 days" lives on the
// tenant row; every charge is claimed under the tenant row lock and recorded
// as 'pending' before Paystack is called, so concurrent passes charge once.

// AutoTopUpWindow is the rolling period the monthly cap covers.
const AutoTopUpWindow = 30 * 24 * time.Hour

// Limits on the owner's settings (mirrored by CHECKs in migration 000046).
const (
	AutoTopUpMinBelowCents = 100    // $1
	AutoTopUpMaxBelowCents = 50_000 // $500
	AutoTopUpMaxCapCents   = 500_000
)

var (
	// ErrAutoTopUpInvalid: the settings break a limit (see ValidateAutoTopUp).
	ErrAutoTopUpInvalid = errors.New("database: invalid automatic top-up settings")
	// ErrAutoTopUpNoCard: turning it on needs pay as you go and a saved card.
	ErrAutoTopUpNoCard = errors.New("database: automatic top-up needs pay as you go and a saved card")
)

// AutoTopUp is an org's automatic top-up rule and state.
type AutoTopUp struct {
	Enabled         bool
	BelowCents      int64
	AmountCents     int64
	MonthlyCapCents int64
	// Read-only state.
	CardOnFile bool
	Plan       string
	// SpentCents is what automatic top-ups charged (or may have charged:
	// pending counts) in the last AutoTopUpWindow.
	SpentCents int64
}

// ValidateAutoTopUp checks the owner's numbers. A top-up must lift the
// balance above the trigger and fit in the monthly cap.
func ValidateAutoTopUp(belowCents, amountCents, capCents int64) error {
	switch {
	case belowCents < AutoTopUpMinBelowCents, belowCents > AutoTopUpMaxBelowCents,
		amountCents < billing.MinTopUpCents, amountCents > billing.MaxTopUpCents,
		capCents < amountCents, capCents > AutoTopUpMaxCapCents,
		belowCents >= amountCents:
		return ErrAutoTopUpInvalid
	}
	return nil
}

// GetAutoTopUp returns tenantID's rule and what it spent in the window ending at now.
func (db *DB) GetAutoTopUp(ctx context.Context, tenantID string, now time.Time) (AutoTopUp, error) {
	var a AutoTopUp
	err := db.pool.QueryRow(ctx, `
		SELECT t.auto_topup, t.auto_topup_below_cents, t.auto_topup_amount_cents, t.auto_topup_monthly_cap_cents,
		       t.paystack_auth_ciphertext IS NOT NULL, t.plan,
		       COALESCE((SELECT sum(amount) FROM billing_topup_attempts a
		                 WHERE a.tenant_id = t.id AND a.status <> 'failed' AND a.created_at > $2), 0)
		FROM tenants t WHERE t.id = $1`, tenantID, now.Add(-AutoTopUpWindow)).Scan(
		&a.Enabled, &a.BelowCents, &a.AmountCents, &a.MonthlyCapCents, &a.CardOnFile, &a.Plan, &a.SpentCents)
	if err != nil {
		return AutoTopUp{}, normalizeErr(err)
	}
	return a, nil
}

// SetAutoTopUp saves the owner's rule. Turning it on requires pay as you go
// and a saved card (ErrAutoTopUpNoCard); turning it off always works.
func (db *DB) SetAutoTopUp(ctx context.Context, tenantID string, enabled bool, belowCents, amountCents, capCents int64, now time.Time) (AutoTopUp, error) {
	if err := ValidateAutoTopUp(belowCents, amountCents, capCents); err != nil {
		return AutoTopUp{}, err
	}
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return AutoTopUp{}, fmt.Errorf("database: begin auto top-up: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var plan string
	var card bool
	if err := tx.QueryRow(ctx, `SELECT plan, paystack_auth_ciphertext IS NOT NULL FROM tenants WHERE id = $1 FOR UPDATE`, tenantID).Scan(&plan, &card); err != nil {
		return AutoTopUp{}, normalizeErr(err)
	}
	if enabled && (plan != billing.PlanPayg || !card) {
		return AutoTopUp{}, ErrAutoTopUpNoCard
	}
	if _, err := tx.Exec(ctx, `
		UPDATE tenants SET auto_topup = $2, auto_topup_below_cents = $3,
		       auto_topup_amount_cents = $4, auto_topup_monthly_cap_cents = $5
		WHERE id = $1`, tenantID, enabled, belowCents, amountCents, capCents); err != nil {
		return AutoTopUp{}, fmt.Errorf("database: save auto top-up: %w", normalizeErr(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return AutoTopUp{}, fmt.Errorf("database: commit auto top-up: %w", normalizeErr(err))
	}
	return db.GetAutoTopUp(ctx, tenantID, now)
}

// AutoTopUpCandidates lists tenants whose balance is below their trigger.
// Only a prefilter: ClaimAutoTopUp re-checks everything under the row lock.
func (db *DB) AutoTopUpCandidates(ctx context.Context) ([]string, error) {
	rows, err := db.pool.Query(ctx, `
		SELECT id FROM tenants
		WHERE auto_topup AND plan = 'payg' AND plan_status = 'active'
		  AND paystack_auth_ciphertext IS NOT NULL
		  AND credit_emails < auto_topup_below_cents * $1`, billing.CreditsPerCent)
	if err != nil {
		return nil, fmt.Errorf("database: auto top-up candidates: %w", normalizeErr(err))
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// TopUpClaim is one claimed (status 'pending', committed) top-up charge.
// Exactly one caller receives a given claim; only it may call Paystack.
type TopUpClaim struct {
	TenantID       string
	TenantName     string
	Amount         int64
	Reference      string
	Email          string
	AuthCiphertext []byte
	AuthNonce      []byte
}

// ClaimAutoTopUp decides under SELECT ... FOR UPDATE whether a top-up is due
// and, if so, records it 'pending' before returning. (nil, nil) means no
// charge now. All required:
//   - auto_topup on, pay as you go, active, card and email on file;
//   - balance below the trigger;
//   - no pending attempt (an unknown outcome blocks every further charge
//     until it is reconciled; also a unique index);
//   - charged-or-pending in the last 30 days + this amount <= monthly cap.
//
// The amount is the tenant's saved setting, never a request value.
func (db *DB) ClaimAutoTopUp(ctx context.Context, tenantID string, now time.Time) (*TopUpClaim, error) {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("database: begin top-up claim: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		c                    TopUpClaim
		on                   bool
		plan, status         string
		credits, below, capC int64
		email                *string
	)
	err = tx.QueryRow(ctx, `
		SELECT name, auto_topup, plan, plan_status, credit_emails,
		       auto_topup_below_cents, auto_topup_amount_cents, auto_topup_monthly_cap_cents,
		       paystack_auth_ciphertext, paystack_auth_nonce, paystack_auth_email
		FROM tenants WHERE id = $1 FOR UPDATE`, tenantID).Scan(
		&c.TenantName, &on, &plan, &status, &credits, &below, &c.Amount, &capC,
		&c.AuthCiphertext, &c.AuthNonce, &email)
	if err != nil {
		return nil, fmt.Errorf("database: lock tenant for top-up: %w", normalizeErr(err))
	}
	if !on || plan != billing.PlanPayg || status != "active" ||
		len(c.AuthCiphertext) == 0 || len(c.AuthNonce) == 0 || email == nil || *email == "" ||
		credits >= billing.CreditsFor(below) {
		return nil, nil
	}
	var pending int
	var spent int64
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'pending'),
		       COALESCE(sum(amount) FILTER (WHERE status <> 'failed' AND created_at > $2), 0)
		FROM billing_topup_attempts WHERE tenant_id = $1`, tenantID, now.Add(-AutoTopUpWindow)).Scan(&pending, &spent); err != nil {
		return nil, fmt.Errorf("database: read top-up attempts: %w", normalizeErr(err))
	}
	if pending > 0 || spent+c.Amount > capC {
		return nil, nil
	}
	c.TenantID = tenantID
	c.Email = *email
	c.Reference = billing.TopUpReference(tenantID, now.UnixMicro())
	if _, err := tx.Exec(ctx, `
		INSERT INTO billing_topup_attempts (reference, tenant_id, amount, status, created_at)
		VALUES ($1, $2, $3, 'pending', $4)`, c.Reference, tenantID, c.Amount, now); err != nil {
		if errors.Is(normalizeErr(err), ErrConflict) {
			return nil, nil // another pass holds a pending charge
		}
		return nil, fmt.Errorf("database: record top-up attempt: %w", normalizeErr(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("database: commit top-up claim: %w", normalizeErr(err))
	}
	return &c, nil
}

// FinishTopUpAttempt settles a PENDING attempt. A failure also turns
// automatic top-up off, so a bad card is never charged again on its own.
// It never rewrites a settled attempt (returns false then).
func (db *DB) FinishTopUpAttempt(ctx context.Context, reference string, succeeded bool, reason string, now time.Time) (bool, error) {
	status := "failed"
	if succeeded {
		status = "succeeded"
	}
	if len(reason) > 500 {
		reason = reason[:500]
	}
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("database: begin finish top-up: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var tenantID string
	err = tx.QueryRow(ctx, `
		UPDATE billing_topup_attempts SET status = $2, failure_reason = NULLIF($3, ''), finished_at = $4
		WHERE reference = $1 AND status = 'pending' RETURNING tenant_id`, reference, status, reason, now).Scan(&tenantID)
	if errors.Is(normalizeErr(err), ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("database: finish top-up: %w", normalizeErr(err))
	}
	if !succeeded {
		if _, err := tx.Exec(ctx, `UPDATE tenants SET auto_topup = false WHERE id = $1`, tenantID); err != nil {
			return false, fmt.Errorf("database: turn off auto top-up: %w", normalizeErr(err))
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("database: commit finish top-up: %w", normalizeErr(err))
	}
	return true, nil
}

// PendingTopUpAttempts returns pending attempts created at or before
// olderThan (outcome unknown; to be verified with Paystack).
func (db *DB) PendingTopUpAttempts(ctx context.Context, olderThan time.Time) ([]TopUpClaim, error) {
	rows, err := db.pool.Query(ctx, `
		SELECT a.tenant_id, t.name, a.amount, a.reference
		FROM billing_topup_attempts a JOIN tenants t ON t.id = a.tenant_id
		WHERE a.status = 'pending' AND a.created_at <= $1 ORDER BY a.created_at`, olderThan)
	if err != nil {
		return nil, fmt.Errorf("database: pending top-ups: %w", normalizeErr(err))
	}
	defer rows.Close()
	var out []TopUpClaim
	for rows.Next() {
		var c TopUpClaim
		if err := rows.Scan(&c.TenantID, &c.TenantName, &c.Amount, &c.Reference); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
