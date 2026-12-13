package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Ferousco-dev/mailx/internal/billing"
	"github.com/jackc/pgx/v5"
)

type WebhookSubscription struct {
	ID               string
	TenantID         string
	URL              string
	SecretCiphertext []byte
	SecretNonce      []byte
	EventTypes       []string
	CreatedAt        time.Time
	UpdatedAt        time.Time
	DisabledAt       *time.Time
}

type NewWebhookSubscription struct {
	TenantID         string
	URL              string
	SecretCiphertext []byte
	SecretNonce      []byte
	EventTypes       []string
}

type WebhookCursor struct {
	CreatedAt time.Time
	ID        string
}

func (db *DB) InsertWebhookSubscription(ctx context.Context, in NewWebhookSubscription) (WebhookSubscription, error) {
	if in.TenantID == "" || in.URL == "" || len(in.SecretCiphertext) == 0 || len(in.SecretNonce) == 0 || len(in.EventTypes) == 0 {
		return WebhookSubscription{}, errors.New("database: incomplete webhook subscription")
	}
	id, err := newID()
	if err != nil {
		return WebhookSubscription{}, err
	}
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return WebhookSubscription{}, fmt.Errorf("database: begin webhook insert: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := db.lockWebhookSlot(ctx, tx, in.TenantID); err != nil {
		return WebhookSubscription{}, err
	}
	var out WebhookSubscription
	err = tx.QueryRow(ctx, `
		INSERT INTO webhook_subscriptions
			(id, tenant_id, url, secret_ciphertext, secret_nonce, event_types)
		VALUES ($1,$2,$3,$4,$5,$6)
		RETURNING id, tenant_id, url, secret_ciphertext, secret_nonce, event_types,
		          created_at, updated_at, disabled_at`,
		id, in.TenantID, in.URL, in.SecretCiphertext, in.SecretNonce, in.EventTypes,
	).Scan(&out.ID, &out.TenantID, &out.URL, &out.SecretCiphertext, &out.SecretNonce,
		&out.EventTypes, &out.CreatedAt, &out.UpdatedAt, &out.DisabledAt)
	if err != nil {
		return WebhookSubscription{}, fmt.Errorf("database: insert webhook subscription: %w", normalizeErr(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return WebhookSubscription{}, fmt.Errorf("database: commit webhook insert: %w", normalizeErr(err))
	}
	return out, nil
}

// lockWebhookSlot enforces the plan's endpoint cap inside the insert's
// transaction. Locking the tenant row serializes creates for one tenant, so
// two requests at the cap cannot both pass (CheckWebhookLimit is only the
// early, cheap refusal). Disabled endpoints do not count. Inert when plans
// are not enforced or the plan is unlimited.
func (db *DB) lockWebhookSlot(ctx context.Context, tx pgx.Tx, tenantID string) error {
	if !db.PlanEnforcementEnabled() {
		return nil
	}
	var planID string
	if err := tx.QueryRow(ctx, `SELECT plan FROM tenants WHERE id = $1 FOR NO KEY UPDATE`, tenantID).Scan(&planID); err != nil {
		return fmt.Errorf("database: lock tenant for webhook insert: %w", normalizeErr(err))
	}
	plan := billing.PlanFor(planID)
	if plan.WebhookEndpoints == billing.Unlimited {
		return nil
	}
	var n int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM (
			SELECT 1 FROM webhook_subscriptions WHERE tenant_id = $1 AND disabled_at IS NULL LIMIT $2
		) s`, tenantID, plan.WebhookEndpoints).Scan(&n); err != nil {
		return fmt.Errorf("database: count webhook endpoints: %w", normalizeErr(err))
	}
	if !billing.Within(n, plan.WebhookEndpoints) {
		return planLimitf("the %s plan allows %d webhook endpoint(s)", plan.ID, plan.WebhookEndpoints)
	}
	return nil
}

func (db *DB) GetWebhookSubscription(ctx context.Context, tenantID, id string) (WebhookSubscription, error) {
	var out WebhookSubscription
	err := db.pool.QueryRow(ctx, `
		SELECT id, tenant_id, url, secret_ciphertext, secret_nonce, event_types,
		       created_at, updated_at, disabled_at
		FROM webhook_subscriptions
		WHERE tenant_id = $1 AND id = $2 AND disabled_at IS NULL`, tenantID, id,
	).Scan(&out.ID, &out.TenantID, &out.URL, &out.SecretCiphertext, &out.SecretNonce,
		&out.EventTypes, &out.CreatedAt, &out.UpdatedAt, &out.DisabledAt)
	if err != nil {
		return WebhookSubscription{}, normalizeErr(err)
	}
	return out, nil
}

func (db *DB) ListWebhookSubscriptions(ctx context.Context, tenantID string, limit int, after *WebhookCursor) ([]WebhookSubscription, error) {
	if tenantID == "" || limit <= 0 || limit > 500 {
		return nil, errors.New("database: invalid webhook list parameters")
	}
	var afterTime *time.Time
	var afterID *string
	if after != nil {
		afterTime, afterID = &after.CreatedAt, &after.ID
	}
	rows, err := db.pool.Query(ctx, `
		SELECT id, tenant_id, url, secret_ciphertext, secret_nonce, event_types,
		       created_at, updated_at, disabled_at
		FROM webhook_subscriptions
		WHERE tenant_id = $1 AND disabled_at IS NULL
		  AND ($2::timestamptz IS NULL OR (created_at, id) < ($2, $3))
		ORDER BY created_at DESC, id DESC
		LIMIT $4`, tenantID, afterTime, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("database: list webhook subscriptions: %w", normalizeErr(err))
	}
	defer rows.Close()
	var out []WebhookSubscription
	for rows.Next() {
		var item WebhookSubscription
		if err := rows.Scan(&item.ID, &item.TenantID, &item.URL, &item.SecretCiphertext,
			&item.SecretNonce, &item.EventTypes, &item.CreatedAt, &item.UpdatedAt, &item.DisabledAt); err != nil {
			return nil, fmt.Errorf("database: scan webhook subscription: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (db *DB) RotateWebhookSecret(ctx context.Context, tenantID, id string, ciphertext, nonce []byte) (WebhookSubscription, error) {
	if len(ciphertext) == 0 || len(nonce) == 0 {
		return WebhookSubscription{}, errors.New("database: encrypted webhook secret is empty")
	}
	var out WebhookSubscription
	err := db.pool.QueryRow(ctx, `
		UPDATE webhook_subscriptions
		SET secret_ciphertext = $3, secret_nonce = $4, updated_at = now()
		WHERE tenant_id = $1 AND id = $2 AND disabled_at IS NULL
		RETURNING id, tenant_id, url, secret_ciphertext, secret_nonce, event_types,
		          created_at, updated_at, disabled_at`, tenantID, id, ciphertext, nonce,
	).Scan(&out.ID, &out.TenantID, &out.URL, &out.SecretCiphertext, &out.SecretNonce,
		&out.EventTypes, &out.CreatedAt, &out.UpdatedAt, &out.DisabledAt)
	if err != nil {
		return WebhookSubscription{}, normalizeErr(err)
	}
	return out, nil
}

// DisableWebhookSubscription stops future fan-out and atomically cancels all
// unfinished deliveries. Historical deliveries and attempts remain queryable.
func (db *DB) DisableWebhookSubscription(ctx context.Context, tenantID, id string) error {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("database: begin webhook disable: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE webhook_subscriptions
		SET disabled_at = now(), updated_at = now()
		WHERE tenant_id = $1 AND id = $2 AND disabled_at IS NULL`, tenantID, id)
	if err != nil {
		return fmt.Errorf("database: disable webhook: %w", normalizeErr(err))
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	// Lock and cancel webhook_deliveries BEFORE webhook_delivery_attempts to
	// match CompleteWebhookAttempt and claimWebhookOnce's lock order (H12).
	rows, err := tx.Query(ctx, `
		UPDATE webhook_deliveries
		SET status = 'cancelled', lease_token = NULL, lease_expires_at = NULL, updated_at = now()
		WHERE tenant_id = $1 AND subscription_id = $2
		  AND status IN ('pending','delivering')
		RETURNING id`, tenantID, id)
	if err != nil {
		return fmt.Errorf("database: cancel webhook deliveries: %w", normalizeErr(err))
	}
	var cancelledIDs []string
	for rows.Next() {
		var did string
		if err := rows.Scan(&did); err != nil {
			rows.Close()
			return fmt.Errorf("database: scan cancelled webhook delivery: %w", err)
		}
		cancelledIDs = append(cancelledIDs, did)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("database: iterate cancelled webhook deliveries: %w", normalizeErr(err))
	}
	if len(cancelledIDs) > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE webhook_delivery_attempts
			SET status='failed', completed_at=now(), error_category='subscription_disabled'
			WHERE delivery_id = ANY($1) AND status='in_progress'`, cancelledIDs); err != nil {
			return fmt.Errorf("database: close disabled webhook attempts: %w", normalizeErr(err))
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("database: commit webhook disable: %w", normalizeErr(err))
	}
	return nil
}
