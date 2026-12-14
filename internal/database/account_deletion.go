package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	// ErrAccountAlreadyDeleting signals a second deletion request for an
	// account that already has deletion_requested_at set.
	ErrAccountAlreadyDeleting = errors.New("database: account deletion already requested")
	// ErrMustTransferOwnership blocks deletion when the human owns a workspace
	// that still has other members.
	ErrMustTransferOwnership = errors.New("database: must transfer ownership of shared workspace before deleting account")
	// ErrAccountDeleted signals that a human account or its workspace is
	// pending deletion.
	ErrAccountDeleted = errors.New("database: account is pending deletion")
	// ErrEmailPermanentlyBlocked signals that an email hash belongs to a
	// permanently purged account and may never be registered again.
	ErrEmailPermanentlyBlocked = errors.New("database: email address was permanently deleted and cannot be reused")
	// ErrAccountDeletionTokenInvalid signals an unknown, already-used, or
	// expired account deletion undo token.
	ErrAccountDeletionTokenInvalid = errors.New("database: account deletion undo token invalid or expired")
)

// AccountDeletionResult describes the timestamps and solo workspaces scheduled
// by RequestAccountDeletion.
type AccountDeletionResult struct {
	DeletionRequestedAt time.Time
	PurgeAfter          time.Time
	SoloTenantIDs       []string
}

// PurgeAccountsResult summarizes one PurgeDeletedAccounts pass.
type PurgeAccountsResult struct {
	AccountsPurged   int
	WorkspacesPurged int
	MessagesPurged   int
}

func hashDeletedEmail(email string) string {
	sum := sha256.Sum256([]byte(normalizeEmail(email)))
	return hex.EncodeToString(sum[:])
}

func (db *DB) emailPermanentlyBlockedTx(ctx context.Context, tx pgx.Tx, email string) (bool, error) {
	var exists bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM deleted_email_hashes WHERE email_hash = $1)`, hashDeletedEmail(email)).Scan(&exists)
	if err != nil {
		return false, normalizeErr(err)
	}
	return exists, nil
}

// RequestAccountDeletion atomically schedules a human account for deletion
// after purgeAfter (30 days) in one transaction:
//   - locks the human row FOR UPDATE (concurrent requests get one winner);
//   - locks all workspaces the human belongs to in deterministic tenant_id order;
//   - refuses with ErrMustTransferOwnership if the human owns any workspace
//     that has other members;
//   - marks solo workspaces (where the human is the only member) with the same
//     deletion_requested_at/purge_after, revokes all their API keys, and
//     cancels any active broadcasts so sending stops at once;
//   - revokes all refresh tokens for the human (making live access tokens fail
//     at once via RefreshSessionActive);
//   - denies pending/approved CLI logins and revokes every API key created by
//     the human across all workspaces;
//   - cancels pending invitations, password-reset tokens, email-verification
//     tokens, and MFA challenges;
//   - stores the single-use undo token (hashed) valid until purgeAfter.
func (db *DB) RequestAccountDeletion(ctx context.Context, humanID, undoTokenHash string, now, purgeAfter time.Time) (AccountDeletionResult, error) {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return AccountDeletionResult{}, fmt.Errorf("database: begin account deletion: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var normEmail string
	var existingReq *time.Time
	err = tx.QueryRow(ctx, `
		SELECT normalized_email, deletion_requested_at
		FROM humans
		WHERE id = $1
		FOR UPDATE`, humanID,
	).Scan(&normEmail, &existingReq)
	if err != nil {
		return AccountDeletionResult{}, normalizeErr(err)
	}
	if existingReq != nil {
		return AccountDeletionResult{}, ErrAccountAlreadyDeleting
	}

	type memberRow struct {
		tenantID string
		role     string
	}
	rows, err := tx.Query(ctx, `
		SELECT tenant_id, role
		FROM tenant_members
		WHERE human_id = $1
		ORDER BY tenant_id`, humanID)
	if err != nil {
		return AccountDeletionResult{}, fmt.Errorf("database: list member tenants for deletion: %w", normalizeErr(err))
	}
	var memberships []memberRow
	var tenantIDs []string
	for rows.Next() {
		var m memberRow
		if err := rows.Scan(&m.tenantID, &m.role); err != nil {
			rows.Close()
			return AccountDeletionResult{}, fmt.Errorf("database: scan member tenant: %w", err)
		}
		memberships = append(memberships, m)
		tenantIDs = append(tenantIDs, m.tenantID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return AccountDeletionResult{}, fmt.Errorf("database: iterate member tenants: %w", normalizeErr(err))
	}

	var soloTenantIDs []string
	if len(tenantIDs) > 0 {
		// Lock tenants in deterministic ID order to serialize with invites/removals.
		lockRows, err := tx.Query(ctx, `SELECT id FROM tenants WHERE id = ANY($1) ORDER BY id FOR UPDATE`, tenantIDs)
		if err != nil {
			return AccountDeletionResult{}, fmt.Errorf("database: lock tenants for deletion: %w", normalizeErr(err))
		}
		lockRows.Close()
		if err := lockRows.Err(); err != nil {
			return AccountDeletionResult{}, fmt.Errorf("database: lock tenants err: %w", normalizeErr(err))
		}

		for _, m := range memberships {
			var count int
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM tenant_members WHERE tenant_id = $1`, m.tenantID).Scan(&count); err != nil {
				return AccountDeletionResult{}, fmt.Errorf("database: count tenant members: %w", normalizeErr(err))
			}
			if m.role == "owner" && count > 1 {
				return AccountDeletionResult{}, ErrMustTransferOwnership
			}
			if count == 1 {
				soloTenantIDs = append(soloTenantIDs, m.tenantID)
			}
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE humans
		SET deletion_requested_at = $2, purge_after = $3, updated_at = $2
		WHERE id = $1`, humanID, now, purgeAfter); err != nil {
		return AccountDeletionResult{}, fmt.Errorf("database: mark human deleting: %w", normalizeErr(err))
	}

	if len(soloTenantIDs) > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE tenants
			SET deletion_requested_at = $2, purge_after = $3
			WHERE id = ANY($1)`, soloTenantIDs, now, purgeAfter); err != nil {
			return AccountDeletionResult{}, fmt.Errorf("database: mark solo tenants deleting: %w", normalizeErr(err))
		}
		if _, err := tx.Exec(ctx, `
			UPDATE api_keys
			SET revoked_at = $2
			WHERE tenant_id = ANY($1) AND revoked_at IS NULL`, soloTenantIDs, now); err != nil {
			return AccountDeletionResult{}, fmt.Errorf("database: revoke solo tenant api keys: %w", normalizeErr(err))
		}
		if _, err := tx.Exec(ctx, `
			UPDATE broadcasts
			SET status = 'cancelled', updated_at = $2
			WHERE tenant_id = ANY($1) AND status IN ('accepted', 'expanding')`, soloTenantIDs, now); err != nil {
			return AccountDeletionResult{}, fmt.Errorf("database: cancel solo tenant broadcasts: %w", normalizeErr(err))
		}
	}

	// End every session so refresh tokens and live access tokens fail at once.
	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens
		SET revoked_at = $2
		WHERE human_id = $1 AND revoked_at IS NULL`, humanID, now); err != nil {
		return AccountDeletionResult{}, fmt.Errorf("database: revoke refresh tokens: %w", normalizeErr(err))
	}

	// Revoke pending/approved CLI logins and every API key created by this human.
	if _, err := tx.Exec(ctx, `
		UPDATE cli_logins
		SET status = 'denied'
		WHERE human_id = $1 AND status IN ('pending', 'approved')`, humanID); err != nil {
		return AccountDeletionResult{}, fmt.Errorf("database: revoke cli logins: %w", normalizeErr(err))
	}
	if _, err := tx.Exec(ctx, `
		UPDATE api_keys
		SET revoked_at = $2
		WHERE created_by_human_id = $1 AND revoked_at IS NULL`, humanID, now); err != nil {
		return AccountDeletionResult{}, fmt.Errorf("database: revoke human api keys: %w", normalizeErr(err))
	}

	// Cancel pending invitations, reset tokens, verification tokens, and MFA challenges.
	if _, err := tx.Exec(ctx, `
		DELETE FROM org_invitations
		WHERE accepted_at IS NULL AND (invited_by = $1 OR normalized_email = $2)`, humanID, normEmail); err != nil {
		return AccountDeletionResult{}, fmt.Errorf("database: cancel pending invitations: %w", normalizeErr(err))
	}
	if _, err := tx.Exec(ctx, `
		UPDATE password_reset_tokens
		SET used_at = $2
		WHERE human_id = $1 AND used_at IS NULL`, humanID, now); err != nil {
		return AccountDeletionResult{}, fmt.Errorf("database: cancel password reset tokens: %w", normalizeErr(err))
	}
	if _, err := tx.Exec(ctx, `
		UPDATE email_verification_tokens
		SET used_at = $2
		WHERE human_id = $1 AND used_at IS NULL`, humanID, now); err != nil {
		return AccountDeletionResult{}, fmt.Errorf("database: cancel email verification tokens: %w", normalizeErr(err))
	}
	if _, err := tx.Exec(ctx, `
		UPDATE mfa_challenges
		SET used_at = $2
		WHERE human_id = $1 AND used_at IS NULL`, humanID, now); err != nil {
		return AccountDeletionResult{}, fmt.Errorf("database: cancel mfa challenges: %w", normalizeErr(err))
	}

	if undoTokenHash != "" {
		tokID, err := newID()
		if err != nil {
			return AccountDeletionResult{}, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO account_deletion_tokens (id, human_id, token_hash, expires_at)
			VALUES ($1, $2, $3, $4)`, tokID, humanID, undoTokenHash, purgeAfter); err != nil {
			return AccountDeletionResult{}, fmt.Errorf("database: insert account deletion undo token: %w", normalizeErr(err))
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return AccountDeletionResult{}, fmt.Errorf("database: commit account deletion: %w", normalizeErr(err))
	}
	return AccountDeletionResult{
		DeletionRequestedAt: now,
		PurgeAfter:          purgeAfter,
		SoloTenantIDs:       soloTenantIDs,
	}, nil
}

// CancelAccountDeletion consumes a single-use undo token within the 30-day
// grace period and restores the human account (plus any solo workspaces marked
// for deletion alongside it). Previously revoked sessions and API keys remain
// revoked; the person signs in fresh.
func (db *DB) CancelAccountDeletion(ctx context.Context, tokenHash string, now time.Time) error {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("database: begin cancel account deletion: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var humanID string
	err = tx.QueryRow(ctx, `
		UPDATE account_deletion_tokens
		SET used_at = $2
		WHERE token_hash = $1 AND used_at IS NULL AND expires_at > $2
		RETURNING human_id`, tokenHash, now,
	).Scan(&humanID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAccountDeletionTokenInvalid
	}
	if err != nil {
		return fmt.Errorf("database: consume deletion undo token: %w", normalizeErr(err))
	}

	var deletionRequestedAt *time.Time
	var purgeAfter *time.Time
	err = tx.QueryRow(ctx, `
		SELECT deletion_requested_at, purge_after
		FROM humans
		WHERE id = $1
		FOR UPDATE`, humanID,
	).Scan(&deletionRequestedAt, &purgeAfter)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAccountDeletionTokenInvalid
	}
	if err != nil {
		return fmt.Errorf("database: lock human for restore: %w", normalizeErr(err))
	}
	if deletionRequestedAt == nil || purgeAfter == nil || !purgeAfter.After(now) {
		return ErrAccountDeletionTokenInvalid
	}

	if _, err := tx.Exec(ctx, `
		UPDATE humans
		SET deletion_requested_at = NULL, purge_after = NULL, updated_at = $2
		WHERE id = $1`, humanID, now); err != nil {
		return fmt.Errorf("database: restore human: %w", normalizeErr(err))
	}
	if _, err := tx.Exec(ctx, `
		UPDATE tenants
		SET deletion_requested_at = NULL, purge_after = NULL
		WHERE id IN (SELECT tenant_id FROM tenant_members WHERE human_id = $1)
		  AND deletion_requested_at IS NOT NULL`, humanID); err != nil {
		return fmt.Errorf("database: restore solo tenants: %w", normalizeErr(err))
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("database: commit cancel account deletion: %w", normalizeErr(err))
	}
	return nil
}

// PurgeDeletedAccounts permanently deletes up to limit human accounts whose
// purge_after <= now, along with their solo workspaces (and any remaining raw
// message files via deleteDisk) and records each purged account's normalized
// email SHA-256 hash in deleted_email_hashes so the address can never be
// registered again. Safe to run concurrently across many nodes (FOR UPDATE
// SKIP LOCKED per account) and idempotent when re-run.
func (db *DB) PurgeDeletedAccounts(ctx context.Context, now time.Time, limit int, deleteDisk func(messageID string) error) (PurgeAccountsResult, error) {
	if limit <= 0 {
		limit = 50
	}
	var res PurgeAccountsResult
	for i := 0; i < limit; i++ {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		purged, workspaces, msgs, err := db.purgeOneDeletedAccount(ctx, now, deleteDisk)
		if err != nil {
			return res, err
		}
		if !purged {
			break
		}
		res.AccountsPurged++
		res.WorkspacesPurged += workspaces
		res.MessagesPurged += msgs
	}
	return res, nil
}

func (db *DB) purgeOneDeletedAccount(ctx context.Context, now time.Time, deleteDisk func(messageID string) error) (purged bool, workspaces int, msgs int, err error) {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return false, 0, 0, fmt.Errorf("database: begin account purge: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var humanID, normEmail string
	err = tx.QueryRow(ctx, `
		SELECT id, normalized_email
		FROM humans
		WHERE purge_after IS NOT NULL AND purge_after <= $1
		ORDER BY purge_after, id
		LIMIT 1
		FOR UPDATE SKIP LOCKED`, now,
	).Scan(&humanID, &normEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, 0, 0, nil
	}
	if err != nil {
		return false, 0, 0, fmt.Errorf("database: pick due deleted account: %w", normalizeErr(err))
	}

	// Find solo workspaces marked for deletion that belong solely to this human.
	tRows, err := tx.Query(ctx, `
		SELECT t.id
		FROM tenants t
		JOIN tenant_members tm ON tm.tenant_id = t.id
		WHERE tm.human_id = $1
		  AND t.purge_after IS NOT NULL
		  AND NOT EXISTS (
			SELECT 1 FROM tenant_members other
			WHERE other.tenant_id = t.id AND other.human_id <> $1
		  )
		ORDER BY t.id
		FOR UPDATE OF t`, humanID)
	if err != nil {
		return false, 0, 0, fmt.Errorf("database: list solo workspaces for purge: %w", normalizeErr(err))
	}
	var soloTenantIDs []string
	for tRows.Next() {
		var tid string
		if err := tRows.Scan(&tid); err != nil {
			tRows.Close()
			return false, 0, 0, fmt.Errorf("database: scan solo workspace: %w", err)
		}
		soloTenantIDs = append(soloTenantIDs, tid)
	}
	tRows.Close()
	if err := tRows.Err(); err != nil {
		return false, 0, 0, fmt.Errorf("database: iterate solo workspaces: %w", normalizeErr(err))
	}

	// Delete message disk files before deleting DB rows for solo workspaces.
	if len(soloTenantIDs) > 0 {
		mRows, err := tx.Query(ctx, `SELECT id FROM messages WHERE tenant_id = ANY($1)`, soloTenantIDs)
		if err != nil {
			return false, 0, 0, fmt.Errorf("database: list solo workspace messages for purge: %w", normalizeErr(err))
		}
		var msgIDs []string
		for mRows.Next() {
			var mid string
			if err := mRows.Scan(&mid); err != nil {
				mRows.Close()
				return false, 0, 0, fmt.Errorf("database: scan message id: %w", err)
			}
			msgIDs = append(msgIDs, mid)
		}
		mRows.Close()
		if err := mRows.Err(); err != nil {
			return false, 0, 0, fmt.Errorf("database: iterate message ids: %w", normalizeErr(err))
		}
		if deleteDisk != nil {
			for _, mid := range msgIDs {
				if derr := deleteDisk(mid); derr != nil {
					return false, 0, 0, fmt.Errorf("database: delete disk content for message %s: %w", mid, derr)
				}
			}
		}
		msgs = len(msgIDs)

		// Delete ON DELETE RESTRICT children in FK-safe order before deleting tenants.
		for _, stmt := range []string{
			`DELETE FROM webhook_deliveries WHERE tenant_id = ANY($1)`,
			`DELETE FROM webhook_subscriptions WHERE tenant_id = ANY($1)`,
			`DELETE FROM suppressions WHERE tenant_id = ANY($1)`,
			`DELETE FROM idempotency_keys WHERE tenant_id = ANY($1)`,
			`DELETE FROM api_keys WHERE tenant_id = ANY($1)`,
			`DELETE FROM events WHERE tenant_id = ANY($1)`,
			`DELETE FROM messages WHERE tenant_id = ANY($1)`,
			`DELETE FROM contact_topic_unsubscribes WHERE tenant_id = ANY($1)`,
			`DELETE FROM subscription_topics WHERE tenant_id = ANY($1)`,
			`DELETE FROM tenants WHERE id = ANY($1)`,
		} {
			if _, err := tx.Exec(ctx, stmt, soloTenantIDs); err != nil {
				return false, 0, 0, fmt.Errorf("database: purge solo workspace data: %w", normalizeErr(err))
			}
		}
		workspaces = len(soloTenantIDs)
	}

	// Permanently reserve the email hash before removing the human row.
	if _, err := tx.Exec(ctx, `
		INSERT INTO deleted_email_hashes (email_hash, deleted_at)
		VALUES ($1, $2)
		ON CONFLICT (email_hash) DO NOTHING`, hashDeletedEmail(normEmail), now); err != nil {
		return false, 0, 0, fmt.Errorf("database: record deleted email hash: %w", normalizeErr(err))
	}

	// Deleting the human row cascades to refresh_tokens, tenant_members,
	// human_avatars, human_oauth_identities, mfa_backup_codes, mfa_challenges,
	// password_reset_tokens, email_verification_tokens, account_deletion_tokens,
	// cli_logins, and org_invitations(invited_by), and NULLs api_keys.created_by_human_id.
	if _, err := tx.Exec(ctx, `DELETE FROM humans WHERE id = $1`, humanID); err != nil {
		return false, 0, 0, fmt.Errorf("database: purge human: %w", normalizeErr(err))
	}

	if err := tx.Commit(ctx); err != nil {
		return false, 0, 0, fmt.Errorf("database: commit account purge: %w", normalizeErr(err))
	}
	return true, workspaces, msgs, nil
}
