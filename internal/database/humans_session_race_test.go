package database

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// TestRotateRefreshTokenSerializedAgainstRevokeAllAndResetPassword proves that
// concurrent RotateRefreshToken calls cannot escape RevokeAllRefreshTokensForHuman
// or ResetPassword under PostgreSQL READ COMMITTED (EvalPlanQual).
func TestRotateRefreshTokenSerializedAgainstRevokeAllAndResetPassword(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	h, err := db.CreateHuman(ctx, "Ada", "ada-h4@example.com", "$2a$10$hash")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)

	// 1. Deterministic EvalPlanQual reproducer: hold a row lock on the old
	// refresh token while starting both RotateRefreshToken and
	// RevokeAllRefreshTokensForHuman. Without locking the parent humans row
	// FOR UPDATE, both block on oldID, RevokeAll takes its snapshot before
	// newID exists, Rotate commits newID, and RevokeAll commits without
	// revoking newID.
	for round := range 5 {
		oldTok, err := db.CreateRefreshToken(ctx, h.ID, "old-hash-"+string(rune('a'+round)), now.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}

		holdTx, err := db.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := holdTx.Exec(ctx, `SELECT 1 FROM refresh_tokens WHERE id = $1 FOR UPDATE`, oldTok.ID); err != nil {
			_ = holdTx.Rollback(ctx)
			t.Fatal(err)
		}

		var wg sync.WaitGroup
		var rotErr, revErr error
		var rotated RefreshToken
		wg.Add(2)
		go func() {
			defer wg.Done()
			rotated, rotErr = db.RotateRefreshToken(ctx, oldTok.ID, h.ID, "new-hash-"+string(rune('a'+round)), now.Add(time.Second), now.Add(2*time.Hour))
		}()
		waitForLockWaiters(t, db, 1) // rotation is blocked first
		go func() {
			defer wg.Done()
			revErr = db.RevokeAllRefreshTokensForHuman(ctx, h.ID, now.Add(2*time.Second))
		}()
		waitForLockWaiters(t, db, 2) // revoke-all is blocked too
		_ = holdTx.Rollback(ctx)
		wg.Wait()

		if revErr != nil {
			t.Fatalf("round %d revoke all: %v", round, revErr)
		}
		if rotErr != nil && !errors.Is(rotErr, ErrRefreshTokenRotationLost) {
			t.Fatalf("round %d unexpected rotate err: %v", round, rotErr)
		}
		var active int
		if err := db.pool.QueryRow(ctx, `SELECT COUNT(*) FROM refresh_tokens WHERE human_id = $1 AND revoked_at IS NULL`, h.ID).Scan(&active); err != nil {
			t.Fatal(err)
		}
		if active != 0 {
			t.Fatalf("round %d: %d active refresh token(s) survived RevokeAllRefreshTokensForHuman (rotated=%q, rotErr=%v)", round, active, rotated.ID, rotErr)
		}
	}

	// 2. Same deterministic EvalPlanQual check against ResetPassword.
	for round := range 5 {
		oldTok, err := db.CreateRefreshToken(ctx, h.ID, "reset-old-"+string(rune('a'+round)), now.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		rst, err := db.CreatePasswordResetToken(ctx, h.ID, "rst-hash-"+string(rune('a'+round)), now.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}

		holdTx, err := db.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := holdTx.Exec(ctx, `SELECT 1 FROM refresh_tokens WHERE id = $1 FOR UPDATE`, oldTok.ID); err != nil {
			_ = holdTx.Rollback(ctx)
			t.Fatal(err)
		}

		var wg sync.WaitGroup
		var rotErr, resetErr error
		var rotated RefreshToken
		wg.Add(2)
		go func() {
			defer wg.Done()
			rotated, rotErr = db.RotateRefreshToken(ctx, oldTok.ID, h.ID, "reset-new-"+string(rune('a'+round)), now.Add(time.Second), now.Add(2*time.Hour))
		}()
		waitForLockWaiters(t, db, 1)
		go func() {
			defer wg.Done()
			resetErr = db.ResetPassword(ctx, rst.ID, h.ID, "$2a$10$newhash", now.Add(2*time.Second))
		}()
		waitForLockWaiters(t, db, 2)
		_ = holdTx.Rollback(ctx)
		wg.Wait()

		if resetErr != nil {
			t.Fatalf("reset round %d: %v", round, resetErr)
		}
		if rotErr != nil && !errors.Is(rotErr, ErrRefreshTokenRotationLost) {
			t.Fatalf("reset round %d unexpected rotate err: %v", round, rotErr)
		}
		var active int
		if err := db.pool.QueryRow(ctx, `SELECT COUNT(*) FROM refresh_tokens WHERE human_id = $1 AND revoked_at IS NULL`, h.ID).Scan(&active); err != nil {
			t.Fatal(err)
		}
		if active != 0 {
			t.Fatalf("reset round %d: %d active refresh token(s) survived ResetPassword (rotated=%q, rotErr=%v)", round, active, rotated.ID, rotErr)
		}
	}
}

// waitForLockWaiters blocks until at least want backends in this database are
// waiting on a lock that touches refresh_tokens or humans, so the race rounds
// release the held row only once every racer is really queued behind it (fixed
// sleeps let a round pass without exercising the lock at all). A deadline turns
// a missed wait into a failure instead of a hang.
func waitForLockWaiters(t *testing.T, db *DB, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int
		if err := db.pool.QueryRow(context.Background(), `
			SELECT COUNT(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'
			  AND (query ILIKE '%refresh_tokens%' OR query ILIKE '%humans%')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d racers reached their lock wait", n, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
